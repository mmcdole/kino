package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver"
)

// Probe reports whether serverURL is a Plex server, using the
// unauthenticated /identity endpoint.
func Probe(ctx context.Context, hc *http.Client, serverURL string) error {
	body, err := mediaserver.Fetch(ctx, hc, strings.TrimRight(serverURL, "/")+"/identity")
	if err != nil {
		return err
	}
	if _, err := parseIdentity(body); err != nil {
		return fmt.Errorf("not a Plex server: %w", err)
	}
	return nil
}

// errPINExpired indicates the authentication PIN has expired.
var errPINExpired = errors.New("authentication PIN has expired")

const (
	plexTVBaseURL = "https://plex.tv"
	pinEndpoint   = "/api/v2/pins"
)

// AuthClient handles Plex authentication
type AuthClient struct {
	clientID string
	api      mediaserver.Client
	logger   *slog.Logger
}

// NewAuthClient creates a new authentication client
func NewAuthClient(clientID string, logger *slog.Logger) *AuthClient {
	if logger == nil {
		logger = slog.Default()
	}
	id := normalizeClientID(clientID)
	return &AuthClient{
		clientID: id,
		api: mediaserver.Client{
			Name:    "plex-auth",
			BaseURL: plexTVBaseURL,
			HTTP:    &http.Client{Timeout: 30 * time.Second},
			Header:  plexHeaders(id, ""),
			Logger:  logger,
		},
		logger: logger,
	}
}

// GetPIN generates a new authentication PIN
func (a *AuthClient) GetPIN(ctx context.Context) (pin string, id int, err error) {
	query := url.Values{}
	query.Set("strong", "false")
	query.Set("X-Plex-Product", "Kino")
	query.Set("X-Plex-Client-Identifier", a.clientID)

	body, err := a.api.Do(ctx, mediaserver.Request{Method: http.MethodPost, Path: pinEndpoint, Query: query})
	if err != nil {
		return "", 0, err
	}

	var pinResp pinResponse
	if err := json.Unmarshal(body, &pinResp); err != nil {
		return "", 0, fmt.Errorf("failed to parse PIN response: %w", err)
	}

	a.logger.Info("PIN generated", "pin", pinResp.Code, "id", pinResp.ID)
	return pinResp.Code, pinResp.ID, nil
}

// checkPIN polls for PIN claim status and returns the auth token.
func (a *AuthClient) checkPIN(ctx context.Context, pinID int) (token string, claimed bool, err error) {
	path := fmt.Sprintf("%s/%d", pinEndpoint, pinID)
	body, err := a.api.Do(ctx, mediaserver.Request{Method: http.MethodGet, Path: path})
	if err != nil {
		if errors.Is(err, media.ErrItemNotFound) {
			return "", false, errPINExpired
		}
		return "", false, err
	}

	var pinResp pinResponse
	if err := json.Unmarshal(body, &pinResp); err != nil {
		return "", false, fmt.Errorf("failed to parse PIN response: %w", err)
	}

	if pinResp.AuthToken == "" {
		return "", false, nil // Not yet claimed
	}

	a.logger.Info("PIN claimed successfully")
	return pinResp.AuthToken, true, nil
}

// WaitForPIN polls for PIN claim with exponential backoff.
func (a *AuthClient) WaitForPIN(ctx context.Context, pinID int, timeout time.Duration) (*mediaserver.Credentials, error) {
	deadline := time.Now().Add(timeout)
	interval := 1 * time.Second
	maxInterval := 5 * time.Second

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
			token, claimed, err := a.checkPIN(ctx, pinID)
			if err != nil {
				if errors.Is(err, errPINExpired) || ctx.Err() != nil {
					return nil, err
				}
				a.logger.Warn("PIN check error, retrying", "error", err)
				continue
			}

			if claimed {
				return &mediaserver.Credentials{Token: token}, nil
			}

			// Increase interval up to max
			interval = min(interval*2, maxInterval)
		}
	}

	return nil, errPINExpired
}

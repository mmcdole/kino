package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver/httpx"
)

// Plex-specific errors
var (
	// ErrPINExpired indicates the authentication PIN has expired
	ErrPINExpired = errors.New("authentication PIN has expired")
)

const (
	plexTVBaseURL = "https://plex.tv"
	pinEndpoint   = "/api/v2/pins"
)

// AuthClient handles Plex authentication
type AuthClient struct {
	clientID string
	api      httpx.Client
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
		api: httpx.Client{
			Name:    "plex-auth",
			BaseURL: plexTVBaseURL,
			HTTP:    &http.Client{Timeout: 30 * time.Second},
			Header: func(h http.Header) {
				h.Set("X-Plex-Client-Identifier", id)
				h.Set("X-Plex-Product", "Kino")
				h.Set("X-Plex-Version", "1.0")
				h.Set("User-Agent", userAgent)
			},
			Logger: logger,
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

	body, err := a.api.Do(ctx, httpx.Request{Method: http.MethodPost, Path: pinEndpoint, Query: query})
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

// CheckPIN polls for PIN claim status and returns the auth token
func (a *AuthClient) CheckPIN(ctx context.Context, pinID int) (token string, claimed bool, err error) {
	path := fmt.Sprintf("%s/%d", pinEndpoint, pinID)
	body, err := a.api.Do(ctx, httpx.Request{Method: http.MethodGet, Path: path})
	if err != nil {
		if errors.Is(err, media.ErrItemNotFound) {
			return "", false, ErrPINExpired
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

// WaitForPIN polls for PIN claim with exponential backoff
func (a *AuthClient) WaitForPIN(ctx context.Context, pinID int, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	interval := 1 * time.Second
	maxInterval := 5 * time.Second

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
			token, claimed, err := a.CheckPIN(ctx, pinID)
			if err != nil {
				if errors.Is(err, ErrPINExpired) || ctx.Err() != nil {
					return "", err
				}
				a.logger.Warn("PIN check error, retrying", "error", err)
				continue
			}

			if claimed {
				return token, nil
			}

			// Increase interval up to max
			interval = min(interval*2, maxInterval)
		}
	}

	return "", ErrPINExpired
}

package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver"
)

// Probe reports whether serverURL is a Jellyfin server, using the
// unauthenticated /System/Info/Public endpoint.
func Probe(ctx context.Context, hc *http.Client, serverURL string) error {
	body, err := mediaserver.Fetch(ctx, hc, strings.TrimRight(serverURL, "/")+"/System/Info/Public")
	if err != nil {
		return err
	}
	var info systemInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}
	if !strings.Contains(strings.ToLower(info.ProductName), "jellyfin") {
		return fmt.Errorf("not a Jellyfin server (ProductName: %s)", info.ProductName)
	}
	return nil
}

const (
	authTimeout = 30 * time.Second
)

// Authenticate signs in to a Jellyfin server with a username and password.
// The device ID must be unique per install (see buildAuthHeader).
func Authenticate(ctx context.Context, serverURL, deviceID, username, password string, logger *slog.Logger) (*mediaserver.Credentials, error) {
	if logger == nil {
		logger = slog.Default()
	}

	bodyBytes, err := json.Marshal(map[string]string{
		"Username": username,
		"Pw":       password,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	api := mediaserver.Client{
		Name:    "jellyfin-auth",
		BaseURL: strings.TrimRight(serverURL, "/"),
		HTTP:    &http.Client{Timeout: authTimeout},
		Header: func(h http.Header) {
			h.Set("Authorization", buildAuthHeader("", deviceID))
		},
		Logger: logger,
	}
	respBody, err := api.Do(ctx, mediaserver.Request{
		Method: http.MethodPost,
		Path:   "/Users/AuthenticateByName",
		Body:   bodyBytes,
	})
	if err != nil {
		if errors.Is(err, media.ErrAuthFailed) {
			return nil, fmt.Errorf("%w: check username and password", media.ErrAuthFailed)
		}
		return nil, err
	}

	var authResp authResponse
	if err := json.Unmarshal(respBody, &authResp); err != nil {
		return nil, fmt.Errorf("failed to parse auth response: %w", err)
	}

	return &mediaserver.Credentials{
		Token:    authResp.AccessToken,
		UserID:   authResp.User.ID,
		Username: authResp.User.Name,
	}, nil
}

// buildAuthHeader constructs the Authorization header value.
// The device ID must be unique per install: Jellyfin revokes existing
// tokens when a new login reuses the same device ID, so a shared static
// ID causes intermittent token invalidation across installs.
func buildAuthHeader(token, deviceID string) string {
	if deviceID == "" {
		deviceID = "kino-tui-client" // legacy fallback
	}
	parts := []string{
		`MediaBrowser Client="Kino"`,
		`Device="CLI"`,
		fmt.Sprintf(`DeviceId="%s"`, deviceID),
		`Version="1.0.0"`,
	}

	if token != "" {
		parts = append(parts, fmt.Sprintf(`Token="%s"`, token))
	}

	return strings.Join(parts, ", ")
}

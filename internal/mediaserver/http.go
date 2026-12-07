// Package mediaserver provides the shared HTTP transport and metadata
// normalizers used by the Plex, Jellyfin, and Kivo backend adapters.
package mediaserver

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// Credentials are what a successful server sign-in returns.
type Credentials struct {
	Token    string // Access token for API calls
	UserID   string // User identifier (Jellyfin and Kivo)
	Username string // Display username
}

// Request describes one API call. Only idempotent requests may set Retry:
// repeating a mutation can apply it twice.
type Request struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte // sent as JSON, and again on each retry
	Retry  bool
}

// Client sends requests to one server.
type Client struct {
	Name       string // backend name for log messages
	BaseURL    string
	HTTP       *http.Client
	Header     func(http.Header) // authentication and client identification
	Retries    int
	RetryDelay time.Duration // first backoff; doubles per attempt
	Logger     *slog.Logger
}

func (c *Client) log() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

// Do sends r and returns the response body of a 2xx response. A 401 maps to
// media.ErrAuthFailed, 404 to media.ErrItemNotFound, and a transport failure
// to media.ErrServerOffline wrapping its cause. Retried requests repeat on
// transport failures and 5xx responses. Cancellation is returned as-is.
func (c *Client) Do(ctx context.Context, r Request) ([]byte, error) {
	target := c.BaseURL + r.Path
	if len(r.Query) > 0 {
		target += "?" + r.Query.Encode()
	}
	attempts := 1
	if r.Retry {
		attempts += c.Retries
	}

	var lastErr error
	for attempt := range attempts {
		if attempt > 0 {
			delay := c.RetryDelay << (attempt - 1)
			c.log().Debug("retrying request", "backend", c.Name, "attempt", attempt, "delay", delay, "path", r.Path)
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		body, status, err := c.send(ctx, target, r)
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			lastErr = fmt.Errorf("%w: %w", media.ErrServerOffline, err)
			c.log().Warn("request failed", "backend", c.Name, "error", err, "method", r.Method, "path", r.Path, "attempt", attempt)
		case status == http.StatusUnauthorized:
			return nil, media.ErrAuthFailed
		case status == http.StatusNotFound:
			return nil, media.ErrItemNotFound
		case status >= 500:
			lastErr = &StatusError{Status: status, Body: body}
			c.log().Warn("server error", "backend", c.Name, "status", status, "method", r.Method, "path", r.Path, "attempt", attempt)
		case status >= 200 && status < 300:
			return body, nil
		default:
			c.log().Error("request error", "backend", c.Name, "status", status, "path", r.Path, "body", truncate(body))
			return nil, &StatusError{Status: status, Body: body}
		}
	}
	c.log().Error("request failed", "backend", c.Name, "error", lastErr, "method", r.Method, "path", r.Path)
	return nil, lastErr
}

// StatusError is a response Do could not map to a media error. Body is kept
// so a backend can decode the server's own error document.
type StatusError struct {
	Status int
	Body   []byte
}

func (e *StatusError) Error() string {
	if e.Status >= 500 {
		return fmt.Sprintf("server error: %d - %s", e.Status, truncate(e.Body))
	}
	return fmt.Sprintf("unexpected status code: %d", e.Status)
}

func (c *Client) send(ctx context.Context, target string, r Request) ([]byte, int, error) {
	var body io.Reader
	if r.Body != nil {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, target, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if r.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Header != nil {
		c.Header(req.Header)
	}
	c.log().Debug("request", "backend", c.Name, "method", r.Method, "path", r.Path)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to read response: %w", err)
	}
	return data, resp.StatusCode, nil
}

// truncate bounds response bodies before they reach the log file; a reverse
// proxy's error page can be arbitrarily large.
func truncate(body []byte) string {
	const max = 512
	if len(body) > max {
		return string(body[:max]) + "...(truncated)"
	}
	return string(body)
}

// Fetch GETs an unauthenticated URL, such as a server's public identity
// endpoint, and returns the body of a 200 response. It is for probing a
// server before any client exists, so it neither retries nor maps errors.
func Fetch(ctx context.Context, hc *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	return body, nil
}

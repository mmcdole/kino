// Package plex handles Plex sign-in and access to a Plex Media Server.
package plex

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver"
)

const (
	defaultTimeout = 30 * time.Second
	maxRetries     = 3
	baseRetryDelay = 500 * time.Millisecond
	userAgent      = "Kino/1.0"
)

// Client talks to one Plex server.
type Client struct {
	baseURL string
	token   string
	api     mediaserver.Client
	logger  *slog.Logger

	identityMu        sync.Mutex
	machineIdentifier string // resolved lazily by playlist writes
}

// NewClient creates a new Plex API client.
func NewClient(baseURL, token, clientID string, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		logger:  logger,
	}
	c.api = mediaserver.Client{
		Name:       "plex",
		BaseURL:    c.baseURL,
		HTTP:       &http.Client{Timeout: defaultTimeout},
		Header:     plexHeaders(normalizeClientID(clientID), token),
		Retries:    maxRetries,
		RetryDelay: baseRetryDelay,
		Logger:     logger,
	}
	return c
}

// Libraries returns all available libraries.
func (c *Client) Libraries(ctx context.Context) ([]media.Library, error) {
	container, err := c.getContainer(ctx, "/library/sections", nil)
	if err != nil {
		return nil, err
	}
	return mapLibraries(container.Directory), nil
}

// LibraryItems returns one page of items from a library section.
// If limit == 0, Plex uses its default page size; catalog drives pagination.
func (c *Client) LibraryItems(ctx context.Context, lib media.Library, offset, limit int) ([]media.ListItem, int, error) {
	if lib.Type != media.LibraryMovie && lib.Type != media.LibraryShow {
		return nil, 0, fmt.Errorf("plex does not support %q libraries", lib.Type)
	}
	meta, total, err := c.getLibraryPage(ctx, lib.ID, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	if lib.Type == media.LibraryShow {
		return media.ListItems(mapShows(meta)), total, nil
	}
	return media.ListItems(mapMovies(meta)), total, nil
}

// Seasons returns all seasons for a TV show.
func (c *Client) Seasons(ctx context.Context, showID string) ([]*media.Season, error) {
	container, err := c.getContainer(ctx, fmt.Sprintf("/library/metadata/%s/children", showID), nil)
	if err != nil {
		return nil, err
	}
	return mapSeasons(container.Metadata), nil
}

// Episodes returns all episodes for a season.
func (c *Client) Episodes(ctx context.Context, seasonID string) ([]*media.Item, error) {
	container, err := c.getContainer(ctx, fmt.Sprintf("/library/metadata/%s/children", seasonID), nil)
	if err != nil {
		return nil, err
	}
	return mapEpisodes(container.Metadata), nil
}

// StartPlay returns an item's direct playback URL. The server keeps no play
// to report on.
func (c *Client) StartPlay(ctx context.Context, itemID string, at time.Duration, _ bool) (media.Stream, error) {
	u, err := c.playableURL(ctx, itemID)
	if err != nil {
		return media.Stream{}, err
	}
	return media.Stream{URL: u, Start: at}, nil
}

// playableURL returns a direct playback URL for an item.
func (c *Client) playableURL(ctx context.Context, itemID string) (string, error) {
	container, err := c.getContainer(ctx, fmt.Sprintf("/library/metadata/%s", itemID), nil)
	if err != nil {
		return "", err
	}

	if len(container.Metadata) == 0 {
		return "", media.ErrItemNotFound
	}

	// Extract media URL from the metadata
	m := container.Metadata[0]
	if len(m.Media) == 0 || len(m.Media[0].Part) == 0 {
		return "", media.ErrItemNotFound
	}

	mediaPath := m.Media[0].Part[0].Key
	if mediaPath == "" {
		return "", media.ErrItemNotFound
	}

	// Add token to URL for direct play
	return fmt.Sprintf("%s%s?X-Plex-Token=%s", c.baseURL, mediaPath, c.token), nil
}

// SetWatched marks an item as watched or unwatched.
func (c *Client) SetWatched(ctx context.Context, itemID string, played bool) error {
	if played {
		return c.scrobble(ctx, "/:/scrobble", itemID)
	}
	return c.scrobble(ctx, "/:/unscrobble", itemID)
}

func (c *Client) scrobble(ctx context.Context, path, itemID string) error {
	query := url.Values{}
	query.Set("key", itemID)
	query.Set("identifier", "com.plexapp.plugins.library") // required by some PMS versions
	_, err := c.get(ctx, path, query)
	return err
}

// normalizeClientID ensures a usable X-Plex-Client-Identifier.
// The identifier must be unique per install: plex.tv tracks devices by it,
// so a shared static ID makes every kino install look like the same device
// and re-linking anywhere can invalidate previously issued tokens.
func normalizeClientID(clientID string) string {
	if clientID == "" {
		return "kino-tui-client" // legacy fallback
	}
	return clientID
}

// plexHeaders returns the header hook shared by API and plex.tv auth clients.
func plexHeaders(clientID, token string) func(http.Header) {
	return func(h http.Header) {
		if token != "" {
			h.Set("X-Plex-Token", token)
		}
		h.Set("X-Plex-Client-Identifier", clientID)
		h.Set("X-Plex-Product", "Kino")
		h.Set("X-Plex-Version", "1.0")
		h.Set("User-Agent", userAgent)
	}
}

// get performs an idempotent request, retried on transient failures.
func (c *Client) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	return c.api.Do(ctx, mediaserver.Request{Method: http.MethodGet, Path: path, Query: query, Retry: true})
}

// send performs a mutation. It is never retried.
func (c *Client) send(ctx context.Context, method, path string, query url.Values) ([]byte, error) {
	return c.api.Do(ctx, mediaserver.Request{Method: method, Path: path, Query: query})
}

// parseResponse parses a JSON response into mediaContainer.
func (c *Client) parseResponse(body []byte) (*mediaContainer, error) {
	var resp apiResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		c.logger.Error("JSON parse error", "error", err, "bodyLen", len(body))
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	return &resp.MediaContainer, nil
}

// getContainer fetches a Plex JSON endpoint and returns its MediaContainer.
func (c *Client) getContainer(ctx context.Context, path string, query url.Values) (*mediaContainer, error) {
	body, err := c.get(ctx, path, query)
	if err != nil {
		return nil, err
	}
	return c.parseResponse(body)
}

func (c *Client) getLibraryPage(ctx context.Context, libID string, offset, limit int) ([]metadataItem, int, error) {
	query := url.Values{}
	query.Set("X-Plex-Container-Start", strconv.Itoa(offset))
	if limit > 0 {
		query.Set("X-Plex-Container-Size", strconv.Itoa(limit))
	}
	container, err := c.getContainer(ctx, fmt.Sprintf("/library/sections/%s/all", libID), query)
	if err != nil {
		return nil, 0, err
	}
	totalSize := container.TotalSize
	if totalSize == 0 {
		totalSize = container.Size // Fallback if TotalSize not provided
	}
	return container.Metadata, totalSize, nil
}

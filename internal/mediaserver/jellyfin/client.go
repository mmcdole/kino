// Package jellyfin handles sign-in and media requests for a Jellyfin user.
package jellyfin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver"
)

const (
	defaultTimeout = 60 * time.Second
	maxRetries     = 3
	baseRetryDelay = 500 * time.Millisecond
)

// Client talks to one Jellyfin server as one user.
type Client struct {
	baseURL string
	token   string
	userID  string
	api     mediaserver.Client
}

// NewClient creates a new Jellyfin API client.
func NewClient(baseURL, token, userID, deviceID string, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	authHeader := buildAuthHeader(token, deviceID)
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		userID:  userID,
	}
	c.api = mediaserver.Client{
		Name:    "jellyfin",
		BaseURL: c.baseURL,
		HTTP:    &http.Client{Timeout: defaultTimeout},
		Header: func(h http.Header) {
			h.Set("Authorization", authHeader)
		},
		Retries:    maxRetries,
		RetryDelay: baseRetryDelay,
		Logger:     logger,
	}
	return c
}

// Libraries returns all available libraries (Views).
func (c *Client) Libraries(ctx context.Context) ([]media.Library, error) {
	resp, err := c.getItems(ctx, fmt.Sprintf("/Users/%s/Views", c.userID), nil)
	if err != nil {
		return nil, err
	}
	return mapLibraries(resp.Items), nil
}

// LibraryItems returns one page of items from a movie, show, or mixed library.
func (c *Client) LibraryItems(ctx context.Context, lib media.Library, offset, limit int) ([]media.ListItem, int, error) {
	switch lib.Type {
	case media.LibraryMovie:
		resp, err := c.getLibraryItems(ctx, lib.ID, "Movie", "Overview,DateCreated,MediaSources,MediaStreams", offset, limit)
		if err != nil {
			return nil, 0, err
		}
		return media.ListItems(mapMovies(resp.Items, lib.ID)), resp.TotalRecordCount, nil
	case media.LibraryShow:
		resp, err := c.getLibraryItems(ctx, lib.ID, "Series", "Overview,ChildCount,RecursiveItemCount,DateCreated,DateLastMediaAdded,MediaSources,MediaStreams", offset, limit)
		if err != nil {
			return nil, 0, err
		}
		return media.ListItems(mapShows(resp.Items, lib.ID)), resp.TotalRecordCount, nil
	default:
		resp, err := c.getLibraryItems(ctx, lib.ID, "Movie,Series", "Overview,ChildCount,RecursiveItemCount,DateCreated,DateLastMediaAdded,MediaSources,MediaStreams", offset, limit)
		if err != nil {
			return nil, 0, err
		}
		return mapLibraryContent(resp.Items, lib.ID), resp.TotalRecordCount, nil
	}
}

// Seasons returns all seasons for a TV show.
func (c *Client) Seasons(ctx context.Context, showID string) ([]*media.Season, error) {
	query := url.Values{}
	query.Set("Fields", "ChildCount,RecursiveItemCount")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Shows/%s/Seasons", showID), query)
	if err != nil {
		return nil, err
	}
	return mapSeasons(resp.Items), nil
}

// Episodes returns all episodes for a season.
// Queried by ParentId directly — no need for the extra round-trip that
// looked up the season's series ID first.
func (c *Client) Episodes(ctx context.Context, seasonID string) ([]*media.Item, error) {
	query := url.Values{}
	query.Set("ParentId", seasonID)
	query.Set("Fields", "Overview,MediaSources,MediaStreams,DateCreated")
	query.Set("SortBy", "IndexNumber")
	query.Set("SortOrder", "Ascending")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Users/%s/Items", c.userID), query)
	if err != nil {
		return nil, err
	}
	return mapEpisodes(resp.Items), nil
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
	query := url.Values{}
	query.Set("UserId", c.userID)
	query.Set("MaxStreamingBitrate", "140000000") // High bitrate for direct play

	var resp playbackInfoResponse
	if err := c.getJSON(ctx, fmt.Sprintf("/Items/%s/PlaybackInfo", itemID), query, &resp); err != nil {
		return "", err
	}

	if len(resp.MediaSources) == 0 {
		return "", media.ErrItemNotFound
	}

	source := resp.MediaSources[0]

	// Build direct stream URL
	// Format: /Videos/{itemId}/stream.{container}?Static=true&ApiKey={token}&api_key={token}
	// Both spellings are sent so older and newer servers each find the one they accept.
	streamURL := fmt.Sprintf("%s/Videos/%s/stream.%s?Static=true&ApiKey=%s&api_key=%s",
		c.baseURL, itemID, source.Container, c.token, c.token)

	return streamURL, nil
}

// SetWatched marks an item as watched or unwatched.
func (c *Client) SetWatched(ctx context.Context, itemID string, played bool) error {
	method := http.MethodDelete
	if played {
		method = http.MethodPost
	}
	path := fmt.Sprintf("/Users/%s/PlayedItems/%s", c.userID, itemID)
	if _, err := c.send(ctx, method, path, nil, nil); err != nil {
		return fmt.Errorf("failed to set watched=%t: %w", played, err)
	}
	return nil
}

// getJSON performs an idempotent GET and unmarshals the JSON body into dst.
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, dst any) error {
	body, err := c.api.Do(ctx, mediaserver.Request{Method: http.MethodGet, Path: path, Query: query, Retry: true})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}
	return nil
}

func (c *Client) getItems(ctx context.Context, path string, query url.Values) (itemsResponse, error) {
	var resp itemsResponse
	err := c.getJSON(ctx, path, query, &resp)
	return resp, err
}

func (c *Client) getLibraryItems(ctx context.Context, libID, itemTypes, fields string, offset, limit int) (itemsResponse, error) {
	query := url.Values{}
	query.Set("ParentId", libID)
	query.Set("IncludeItemTypes", itemTypes)
	query.Set("Recursive", "true")
	query.Set("Fields", fields)
	query.Set("StartIndex", strconv.Itoa(offset))
	if limit > 0 {
		query.Set("Limit", strconv.Itoa(limit))
	}
	query.Set("SortBy", "SortName")
	query.Set("SortOrder", "Ascending")
	return c.getItems(ctx, fmt.Sprintf("/Users/%s/Items", c.userID), query)
}

// send performs a mutation with an optional JSON body. It is never retried.
func (c *Client) send(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	r := mediaserver.Request{Method: method, Path: path, Query: query}
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request: %w", err)
		}
		r.Body = data
	}
	return c.api.Do(ctx, r)
}

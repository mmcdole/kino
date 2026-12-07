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

// NewClient creates a new Jellyfin API client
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

// GetLibraries returns all available libraries (Views).
func (c *Client) GetLibraries(ctx context.Context) ([]media.Library, error) {
	resp, err := c.getItems(ctx, fmt.Sprintf("/Users/%s/Views", c.userID), nil)
	if err != nil {
		return nil, err
	}
	return mapLibraries(resp.Items), nil
}

// GetMovies returns paginated movies from a movie library.
func (c *Client) GetMovies(ctx context.Context, libID string, offset, limit int) ([]*media.Item, int, error) {
	resp, err := c.getLibraryItems(ctx, libID, "Movie", "Overview,DateCreated,MediaSources,MediaStreams", offset, limit)
	if err != nil {
		return nil, 0, err
	}
	return mapMovies(resp.Items, libID), resp.TotalRecordCount, nil
}

// GetShows returns paginated TV shows from a show library.
func (c *Client) GetShows(ctx context.Context, libID string, offset, limit int) ([]*media.Show, int, error) {
	resp, err := c.getLibraryItems(ctx, libID, "Series", "Overview,ChildCount,RecursiveItemCount,DateCreated,DateLastMediaAdded,MediaSources,MediaStreams", offset, limit)
	if err != nil {
		return nil, 0, err
	}
	return mapShows(resp.Items, libID), resp.TotalRecordCount, nil
}

// GetMixedContent returns paginated content (movies AND shows) from a mixed library.
// This fetches both types in a single API call with server-side sorting.
func (c *Client) GetMixedContent(ctx context.Context, libID string, offset, limit int) ([]media.ListItem, int, error) {
	resp, err := c.getLibraryItems(ctx, libID, "Movie,Series", "Overview,ChildCount,RecursiveItemCount,DateCreated,DateLastMediaAdded,MediaSources,MediaStreams", offset, limit)
	if err != nil {
		return nil, 0, err
	}
	return mapLibraryContent(resp.Items, libID), resp.TotalRecordCount, nil
}

// GetLibraryItemCount returns the total item count for a library without
// fetching the items. Limit=1 keeps the response tiny while still populating
// TotalRecordCount.
func (c *Client) GetLibraryItemCount(ctx context.Context, libID string, libType media.LibraryType) (int, error) {
	query := url.Values{}
	query.Set("ParentId", libID)
	switch libType {
	case media.LibraryMovie:
		query.Set("IncludeItemTypes", "Movie")
	case media.LibraryShow:
		query.Set("IncludeItemTypes", "Series")
	default: // mixed
		query.Set("IncludeItemTypes", "Movie,Series")
	}
	query.Set("Recursive", "true")
	query.Set("Limit", "1")
	query.Set("EnableTotalRecordCount", "true")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Users/%s/Items", c.userID), query)
	if err != nil {
		return 0, err
	}
	return resp.TotalRecordCount, nil
}

// GetSeasons returns all seasons for a TV show.
func (c *Client) GetSeasons(ctx context.Context, showID string) ([]*media.Season, error) {
	query := url.Values{}
	query.Set("Fields", "ChildCount,RecursiveItemCount")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Shows/%s/Seasons", showID), query)
	if err != nil {
		return nil, err
	}
	return mapSeasons(resp.Items), nil
}

// GetEpisodes returns all episodes for a season.
// Queried by ParentId directly — no need for the extra round-trip that
// looked up the season's series ID first.
func (c *Client) GetEpisodes(ctx context.Context, seasonID string) ([]*media.Item, error) {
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
	return media.Stream{Parts: []media.StreamPart{{URL: u}}, Start: at}, nil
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

// MarkPlayed marks an item as fully watched.
func (c *Client) MarkPlayed(ctx context.Context, itemID string) error {
	path := fmt.Sprintf("/Users/%s/PlayedItems/%s", c.userID, itemID)
	if _, err := c.send(ctx, http.MethodPost, path, nil, nil); err != nil {
		return fmt.Errorf("failed to mark as played: %w", err)
	}
	return nil
}

// MarkUnplayed marks an item as unwatched.
func (c *Client) MarkUnplayed(ctx context.Context, itemID string) error {
	path := fmt.Sprintf("/Users/%s/PlayedItems/%s", c.userID, itemID)
	if _, err := c.send(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return fmt.Errorf("failed to mark as unplayed: %w", err)
	}
	return nil
}

// GetPlaylists returns all user playlists.
func (c *Client) GetPlaylists(ctx context.Context) ([]*media.Playlist, error) {
	query := url.Values{}
	query.Set("IncludeItemTypes", "Playlist")
	query.Set("Recursive", "true")
	query.Set("Fields", "ChildCount,DateCreated")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Users/%s/Items", c.userID), query)
	if err != nil {
		return nil, err
	}
	return mapPlaylists(resp.Items), nil
}

// GetPlaylistItems returns all items in a playlist.
func (c *Client) GetPlaylistItems(ctx context.Context, playlistID string) ([]*media.Item, error) {
	query := url.Values{}
	query.Set("UserId", c.userID)
	query.Set("Fields", "Overview,MediaSources,DateCreated")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Playlists/%s/Items", playlistID), query)
	if err != nil {
		return nil, err
	}
	return mapVideoItems(resp.Items), nil
}

// CreatePlaylist creates a new playlist with the given title and optional initial items.
func (c *Client) CreatePlaylist(ctx context.Context, title string, itemIDs []string) (*media.Playlist, error) {
	reqBody := map[string]any{
		"Name":   title,
		"UserId": c.userID,
	}
	if len(itemIDs) > 0 {
		reqBody["Ids"] = itemIDs
	}

	respBody, err := c.send(ctx, http.MethodPost, "/Playlists", nil, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create playlist: %w", err)
	}

	var createResp struct {
		ID string `json:"Id"`
	}
	if err := json.Unmarshal(respBody, &createResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Return a minimal playlist object - caller can refresh for full details
	return &media.Playlist{
		ID:        createResp.ID,
		Title:     title,
		ItemCount: len(itemIDs),
	}, nil
}

// AddToPlaylist adds items to an existing playlist
func (c *Client) AddToPlaylist(ctx context.Context, playlistID string, itemIDs []string) error {
	if len(itemIDs) == 0 {
		return nil
	}

	query := url.Values{}
	query.Set("Ids", strings.Join(itemIDs, ","))
	query.Set("UserId", c.userID)

	path := fmt.Sprintf("/Playlists/%s/Items", playlistID)
	if _, err := c.send(ctx, http.MethodPost, path, query, nil); err != nil {
		return fmt.Errorf("failed to add items to playlist: %w", err)
	}
	return nil
}

// RemoveFromPlaylist removes an item from a playlist.
// Jellyfin's EntryIds parameter takes the playlist-specific entry ID
// (PlaylistItemId), not the media item's ID — passing an item ID is silently
// ignored (204 with no change). Resolve the entry ID first.
func (c *Client) RemoveFromPlaylist(ctx context.Context, playlistID string, itemID string) error {
	entryID, err := c.resolvePlaylistEntryID(ctx, playlistID, itemID)
	if err != nil {
		return err
	}

	query := url.Values{}
	query.Set("EntryIds", entryID)

	path := fmt.Sprintf("/Playlists/%s/Items", playlistID)
	if _, err := c.send(ctx, http.MethodDelete, path, query, nil); err != nil {
		return fmt.Errorf("failed to remove item from playlist: %w", err)
	}
	return nil
}

// resolvePlaylistEntryID fetches the playlist's items and returns the
// playlist entry ID (PlaylistItemId) for the given media item ID.
func (c *Client) resolvePlaylistEntryID(ctx context.Context, playlistID, itemID string) (string, error) {
	query := url.Values{}
	query.Set("UserId", c.userID)

	resp, err := c.getItems(ctx, fmt.Sprintf("/Playlists/%s/Items", playlistID), query)
	if err != nil {
		return "", err
	}

	for _, item := range resp.Items {
		if item.ID == itemID {
			if item.PlaylistItemID != "" {
				return item.PlaylistItemID, nil
			}
			// Very old servers predate PlaylistItemId; fall back to the
			// item ID, which those versions accepted
			return itemID, nil
		}
	}

	return "", fmt.Errorf("item %s not found in playlist %s", itemID, playlistID)
}

// DeletePlaylist deletes a playlist
func (c *Client) DeletePlaylist(ctx context.Context, playlistID string) error {
	path := fmt.Sprintf("/Items/%s", playlistID)
	if _, err := c.send(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return fmt.Errorf("failed to delete playlist: %w", err)
	}
	return nil
}

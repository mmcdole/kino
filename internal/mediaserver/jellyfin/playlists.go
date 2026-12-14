package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/mmcdole/kino/internal/media"
)

func (c *Client) SupportsShowPlaylists() bool { return false }

// Playlists returns all user playlists.
func (c *Client) Playlists(ctx context.Context) ([]*media.Playlist, error) {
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

// PlaylistItems returns all items in a playlist.
func (c *Client) PlaylistItems(ctx context.Context, playlistID string) ([]media.ListItem, error) {
	query := url.Values{}
	query.Set("UserId", c.userID)
	query.Set("Fields", "Overview,MediaSources,DateCreated")

	resp, err := c.getItems(ctx, fmt.Sprintf("/Playlists/%s/Items", playlistID), query)
	if err != nil {
		return nil, err
	}
	return media.ListItems(mapVideoItems(resp.Items)), nil
}

// CreatePlaylist creates a new playlist with the given title and optional initial item.
func (c *Client) CreatePlaylist(ctx context.Context, title, itemID string) error {
	reqBody := map[string]any{
		"Name":   title,
		"UserId": c.userID,
	}
	if itemID != "" {
		reqBody["Ids"] = []string{itemID}
	}

	if _, err := c.send(ctx, http.MethodPost, "/Playlists", nil, reqBody); err != nil {
		return fmt.Errorf("failed to create playlist: %w", err)
	}
	return nil
}

// AddToPlaylist adds an item to an existing playlist.
func (c *Client) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	if itemID == "" {
		return nil
	}

	query := url.Values{}
	query.Set("Ids", itemID)
	query.Set("UserId", c.userID)

	path := fmt.Sprintf("/Playlists/%s/Items", playlistID)
	if _, err := c.send(ctx, http.MethodPost, path, query, nil); err != nil {
		return fmt.Errorf("failed to add item to playlist: %w", err)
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

// DeletePlaylist deletes a playlist.
func (c *Client) DeletePlaylist(ctx context.Context, playlistID string) error {
	path := fmt.Sprintf("/Items/%s", playlistID)
	if _, err := c.send(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return fmt.Errorf("failed to delete playlist: %w", err)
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

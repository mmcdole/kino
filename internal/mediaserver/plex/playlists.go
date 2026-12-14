package plex

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/mmcdole/kino/internal/media"
)

func (c *Client) SupportsShowPlaylists() bool { return false }

// Playlists returns all user playlists.
func (c *Client) Playlists(ctx context.Context) ([]*media.Playlist, error) {
	container, err := c.getContainer(ctx, "/playlists", nil)
	if err != nil {
		return nil, err
	}
	return mapPlaylists(container.Metadata), nil
}

// PlaylistItems returns all items in a playlist.
func (c *Client) PlaylistItems(ctx context.Context, playlistID string) ([]media.ListItem, error) {
	container, err := c.getContainer(ctx, fmt.Sprintf("/playlists/%s/items", playlistID), nil)
	if err != nil {
		return nil, err
	}
	return media.ListItems(mapVideoItems(container.Metadata)), nil
}

// CreatePlaylist creates a new playlist with the given title and initial item.
// Plex does not support creating empty playlists, so itemID is required.
func (c *Client) CreatePlaylist(ctx context.Context, title, itemID string) error {
	if itemID == "" {
		return fmt.Errorf("plex does not support creating empty playlists")
	}

	identity, err := c.serverIdentity(ctx)
	if err != nil {
		return err
	}

	query := url.Values{}
	query.Set("type", "video")
	query.Set("title", title)
	query.Set("smart", "0")
	query.Set("uri", metadataURI(identity, itemID))

	if _, err := c.send(ctx, http.MethodPost, "/playlists", query); err != nil {
		return fmt.Errorf("failed to create playlist: %w", err)
	}
	return nil
}

// AddToPlaylist adds an item to an existing playlist.
func (c *Client) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	if itemID == "" {
		return nil
	}

	identity, err := c.serverIdentity(ctx)
	if err != nil {
		return err
	}
	query := url.Values{}
	query.Set("uri", metadataURI(identity, itemID))

	if _, err := c.send(ctx, http.MethodPut, fmt.Sprintf("/playlists/%s/items", playlistID), query); err != nil {
		return fmt.Errorf("failed to add item to playlist: %w", err)
	}
	return nil
}

// RemoveFromPlaylist removes an item from a playlist.
// Plex requires the playlist-specific entry ID (playlistItemID), not the media's ratingKey.
// This method fetches playlist items to resolve the correct entry ID internally.
func (c *Client) RemoveFromPlaylist(ctx context.Context, playlistID string, itemID string) error {
	container, err := c.getContainer(ctx, fmt.Sprintf("/playlists/%s/items", playlistID), nil)
	if err != nil {
		return err
	}

	var entryID int
	found := false
	for _, m := range container.Metadata {
		if m.RatingKey == itemID && m.PlaylistItemID > 0 {
			entryID = m.PlaylistItemID
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("item %s not found in playlist %s", itemID, playlistID)
	}

	deletePath := fmt.Sprintf("/playlists/%s/items/%d", playlistID, entryID)
	if _, err := c.send(ctx, http.MethodDelete, deletePath, nil); err != nil {
		return fmt.Errorf("failed to remove item from playlist: %w", err)
	}
	return nil
}

// DeletePlaylist deletes a playlist.
func (c *Client) DeletePlaylist(ctx context.Context, playlistID string) error {
	path := fmt.Sprintf("/playlists/%s", playlistID)
	if _, err := c.send(ctx, http.MethodDelete, path, nil); err != nil {
		return fmt.Errorf("failed to delete playlist: %w", err)
	}
	return nil
}

func metadataURI(identity, ids string) string {
	return fmt.Sprintf("server://%s/com.plexapp.plugins.library/library/metadata/%s", identity, ids)
}

// serverIdentity is lazy so startup and offline browsing never wait for it.
// Failed lookups remain retryable; only a validated identity is cached.
func (c *Client) serverIdentity(ctx context.Context) (string, error) {
	c.identityMu.Lock()
	defer c.identityMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.machineIdentifier != "" {
		return c.machineIdentifier, nil
	}
	body, err := c.get(ctx, "/identity", nil)
	if err != nil {
		return "", fmt.Errorf("resolve Plex identity: %w", err)
	}
	id, err := parseIdentity(body)
	if err != nil {
		return "", err
	}
	c.machineIdentifier = id
	return id, nil
}

// parseIdentity returns the machine identifier from a /identity response,
// which Plex sends as XML or JSON depending on the Accept header.
func parseIdentity(body []byte) (string, error) {
	var identity struct {
		MachineIdentifier string `xml:"machineIdentifier,attr" json:"machineIdentifier"`
	}
	var err error
	if strings.HasPrefix(strings.TrimSpace(string(body)), "<") {
		err = xml.Unmarshal(body, &identity)
	} else {
		var response struct {
			MediaContainer struct {
				MachineIdentifier string `json:"machineIdentifier"`
			} `json:"MediaContainer"`
		}
		err = json.Unmarshal(body, &response)
		identity.MachineIdentifier = response.MediaContainer.MachineIdentifier
	}
	if err != nil {
		return "", fmt.Errorf("parse Plex identity: %w", err)
	}
	if identity.MachineIdentifier == "" {
		return "", fmt.Errorf("Plex identity missing machineIdentifier")
	}
	return identity.MachineIdentifier, nil
}

package kivo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mmcdole/kino/internal/media"
)

// listWorksPageSize is the page size for GET /api/v1/lists/{id}/works (spec max 200).
var listWorksPageSize = 200

var listWorkKinds = []string{"movie", "series", "episode"}

// SupportsShowPlaylists reports that Kivo lists hold TV shows directly.
func (c *Client) SupportsShowPlaylists() bool { return true }

// Playlists returns the user's lists (Watchlist, manual lists, and smart lists).
func (c *Client) Playlists(ctx context.Context) ([]*media.Playlist, error) {
	// Smart lists only include workCount when previews are requested.
	var resp workLists
	if err := c.get(ctx, "/lists", url.Values{"previews": {"true"}}, &resp); err != nil {
		return nil, err
	}
	out := make([]*media.Playlist, 0, len(resp.Items))
	for _, l := range resp.Items {
		if l.Kind != "manual" && l.Kind != "smart" {
			c.logger.Info("leaving out a list kind kino can't show", "list", l.Name, "kind", l.Kind)
			continue
		}
		out = append(out, &media.Playlist{
			ID:        l.ID,
			Title:     l.Name,
			ItemCount: l.WorkCount,
			Smart:     l.Kind == "smart",
			BuiltIn:   l.BuiltIn,
		})
	}
	return out, nil
}

// PlaylistItems returns all movies, series, and episodes in a list.
func (c *Client) PlaylistItems(ctx context.Context, playlistID string) ([]media.ListItem, error) {
	path := "/lists/" + url.PathEscape(playlistID) + "/works"
	var (
		items      []media.ListItem
		seen       = make(map[string]struct{})
		offset     = 0
		knownTotal = 0
		pageSize   = listWorksPageSize
	)
	for {
		q := url.Values{
			"kind":   listWorkKinds,
			"offset": {strconv.Itoa(offset)},
			"limit":  {strconv.Itoa(pageSize)},
		}
		var page workPage
		if err := c.get(ctx, path, q, &page); err != nil {
			return nil, err
		}
		if page.Total != nil && *page.Total > 0 {
			knownTotal = *page.Total
		}
		for _, w := range page.Items {
			if _, dup := seen[w.ID]; dup {
				continue
			}
			seen[w.ID] = struct{}{}
			switch w.Kind {
			case "series":
				items = append(items, mapShow(w, ""))
			case "movie", "episode":
				items = append(items, mapItem(w, ""))
			}
		}
		offset += len(page.Items)
		if len(page.Items) == 0 || (knownTotal > 0 && offset >= knownTotal) || (knownTotal == 0 && len(page.Items) < pageSize) {
			break
		}
	}
	return items, nil
}

// CreatePlaylist creates a manual list and optionally adds an initial work.
func (c *Client) CreatePlaylist(ctx context.Context, title, itemID string) error {
	var created workList
	if err := c.send(ctx, http.MethodPost, "/lists", listCreate{Name: title}, &created); err != nil {
		return err
	}
	if itemID == "" {
		return nil
	}
	if created.ID == "" {
		return fmt.Errorf("created list %q, but server returned no list ID", title)
	}
	if err := c.AddToPlaylist(ctx, created.ID, itemID); err != nil {
		return fmt.Errorf("created list %q, but failed to add item: %w", title, err)
	}
	return nil
}

// AddToPlaylist adds a work to a manual list.
func (c *Client) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	if itemID == "" {
		return nil
	}
	return c.send(ctx, http.MethodPost, "/lists/"+url.PathEscape(playlistID)+"/works", listWorkAdd{WorkID: itemID}, nil)
}

// RemoveFromPlaylist removes a work from a manual list.
func (c *Client) RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error {
	path := "/lists/" + url.PathEscape(playlistID) + "/works/" + url.PathEscape(itemID)
	return c.send(ctx, http.MethodDelete, path, nil, nil)
}

// DeletePlaylist deletes a list.
func (c *Client) DeletePlaylist(ctx context.Context, playlistID string) error {
	return c.send(ctx, http.MethodDelete, "/lists/"+url.PathEscape(playlistID), nil, nil)
}

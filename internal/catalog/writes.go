package catalog

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// SetWatched marks item played or unplayed on the server and patches affected
// cached lists (including parent show and season unwatched counts for episodes).
// If the server call fails, affected cache entries are expired so the next read
// re-fetches from the server.
func (c *Catalog) SetWatched(ctx context.Context, item media.Item, played bool) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	err := c.backend.SetWatched(ctx, item.ID, played)

	c.mu.Lock()
	defer c.mu.Unlock()

	keys := c.watchKeysLocked(item)
	if err != nil {
		c.expireLocked(keys)
		return err
	}
	c.patchWatchLocked(keys, item, played)
	return nil
}

// CreatePlaylist creates a playlist on the server (with optional initial itemID)
// and expires cached playlist lists.
func (c *Catalog) CreatePlaylist(ctx context.Context, title, itemID string) error {
	return c.runPlaylistWrite(ctx, "", func(ctx context.Context) error {
		return c.backend.CreatePlaylist(ctx, title, itemID)
	})
}

// AddToPlaylist adds itemID to playlistID on the server and expires affected
// playlist caches.
func (c *Catalog) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context) error {
		return c.backend.AddToPlaylist(ctx, playlistID, itemID)
	})
}

// RemoveFromPlaylist removes itemID from playlistID on the server and expires
// affected playlist caches.
func (c *Catalog) RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context) error {
		return c.backend.RemoveFromPlaylist(ctx, playlistID, itemID)
	})
}

// DeletePlaylist deletes playlistID on the server, removes its cached items,
// and expires the cached playlist list.
func (c *Catalog) DeletePlaylist(ctx context.Context, playlistID string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	err := c.backend.DeletePlaylist(ctx, playlistID)

	c.mu.Lock()
	c.expireLocked([]string{keyPlaylists})
	if err == nil && playlistID != "" {
		c.deleteLocked(keyPlaylist(playlistID))
	} else if playlistID != "" {
		c.expireLocked([]string{keyPlaylist(playlistID)})
	}
	c.mu.Unlock()
	return err
}

func (c *Catalog) runPlaylistWrite(ctx context.Context, playlistID string, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	err := fn(ctx)

	keys := []string{keyPlaylists}
	if playlistID != "" {
		keys = append(keys, keyPlaylist(playlistID))
	}
	c.mu.Lock()
	c.expireLocked(keys)
	c.mu.Unlock()
	return err
}

// watchKeysLocked returns the exact cache keys that could hold item or its
// parent show/season.
func (c *Catalog) watchKeysLocked(item media.Item) []string {
	seen := make(map[string]bool)
	var keys []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}

	addedLibrary := false
	if item.LibraryID != "" {
		k := keyLibrary(item.LibraryID)
		if _, ok := c.getLocked(k); ok {
			add(k)
			addedLibrary = true
		}
	}
	if !addedLibrary {
		// LibraryID is absent or isn't a top-level library key (e.g. Plex "0" or
		// Jellyfin subfolder parent on playlist items): check all known libraries.
		if e, ok := c.getLocked(keyLibraries); ok {
			for _, lib := range toLibraries(e.Items) {
				add(keyLibrary(lib.ID))
			}
		}
		for k := range c.entries {
			if strings.HasPrefix(k, "library:") {
				add(k)
			}
		}
	}
	if item.ShowID != "" {
		add(keySeasons(item.ShowID))
	}
	if item.ParentID != "" {
		add(keyEpisodes(item.ParentID))
	}
	if e, ok := c.getLocked(keyPlaylists); ok {
		for _, pl := range castItems[*media.Playlist](e.Items) {
			add(keyPlaylist(pl.ID))
		}
	}
	for k := range c.entries {
		if strings.HasPrefix(k, "playlist:") {
			add(k)
		}
	}
	return keys
}

// expireLocked zeroes FetchedAt for each cached key, keeping items available
// for offline browsing while forcing the next read to re-fetch.
func (c *Catalog) expireLocked(keys []string) {
	for _, k := range keys {
		e, ok := c.getLocked(k)
		if !ok || e.FetchedAt.IsZero() {
			continue
		}
		e.FetchedAt = time.Time{}
		c.putLocked(k, e)
	}
}

// patchWatchLocked takes the parent count delta from the original cache
// before replacing any items. Readers may still hold the old slices.
func (c *Catalog) patchWatchLocked(keys []string, target media.Item, played bool) {
	entries := make(map[string]cacheEntry, len(keys))
	for _, key := range keys {
		if e, ok := c.getLocked(key); ok {
			entries[key] = e
		}
	}

	delta := unwatchedDelta(entries, target, played)
	for key, e := range entries {
		var updated []media.ListItem
		for i, item := range e.Items {
			replacement := patchWatchItem(item, &target, played, delta)
			if replacement == nil {
				continue
			}
			if updated == nil {
				updated = slices.Clone(e.Items)
			}
			updated[i] = replacement
		}
		if updated != nil {
			e.Items = updated
			c.putLocked(key, e)
		}
	}
}

// The season's episode list takes precedence over stale playlist copies.
// Without it, any copy that changes contributes one adjustment in total.
func unwatchedDelta(entries map[string]cacheEntry, target media.Item, played bool) int {
	if target.ShowID == "" {
		return 0
	}
	delta := 1
	if played {
		delta = -1
	}
	episodeKey := keyEpisodes(target.ParentID)
	found := false
	for _, item := range entries[episodeKey].Items {
		if ep, ok := item.(*media.Item); ok && ep.ID == target.ID {
			found = true
			if ep.IsPlayed != played {
				return delta
			}
		}
	}
	if found {
		return 0
	}
	for _, e := range entries {
		for _, item := range e.Items {
			if ep, ok := item.(*media.Item); ok && ep.ID == target.ID && ep.IsPlayed != played {
				return delta
			}
		}
	}
	return 0
}

// patchWatchItem returns a replacement only for the target or an affected parent.
func patchWatchItem(item media.ListItem, target *media.Item, played bool, delta int) media.ListItem {
	switch v := item.(type) {
	case *media.Item:
		if v.ID == target.ID && (v.IsPlayed != played || v.ViewOffset != 0) {
			m := *v
			m.IsPlayed, m.ViewOffset = played, 0
			return &m
		}
	case *media.Show:
		if delta != 0 && v.ID == target.ShowID {
			s := *v
			s.UnwatchedCount = adjustUnwatched(s.UnwatchedCount, delta, s.EpisodeCount)
			return &s
		}
	case *media.Season:
		if delta != 0 && v.ID == target.ParentID {
			s := *v
			s.UnwatchedCount = adjustUnwatched(s.UnwatchedCount, delta, s.EpisodeCount)
			return &s
		}
	}
	return nil
}

// adjustUnwatched applies delta to an unwatched count, bounded by the episode
// count when it is known (non-zero; Kivo's series cards don't carry it).
func adjustUnwatched(unwatched, delta, episodes int) int {
	unwatched = max(unwatched+delta, 0)
	if episodes > 0 {
		unwatched = min(unwatched, episodes)
	}
	return unwatched
}

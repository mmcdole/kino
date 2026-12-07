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
	return c.runPlaylistWrite(ctx, "", func(ctx context.Context, p PlaylistBackend) error {
		return p.CreatePlaylist(ctx, title, itemID)
	})
}

// AddToPlaylist adds itemID to playlistID on the server and expires affected
// playlist caches.
func (c *Catalog) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context, p PlaylistBackend) error {
		return p.AddToPlaylist(ctx, playlistID, itemID)
	})
}

// RemoveFromPlaylist removes itemID from playlistID on the server and expires
// affected playlist caches.
func (c *Catalog) RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context, p PlaylistBackend) error {
		return p.RemoveFromPlaylist(ctx, playlistID, itemID)
	})
}

// DeletePlaylist deletes playlistID on the server, removes its cached items,
// and expires the cached playlist list.
func (c *Catalog) DeletePlaylist(ctx context.Context, playlistID string) error {
	if c.playlists == nil {
		return ErrNoPlaylists
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	err := c.playlists.DeletePlaylist(ctx, playlistID)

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

func (c *Catalog) runPlaylistWrite(ctx context.Context, playlistID string, fn func(context.Context, PlaylistBackend) error) error {
	if c.playlists == nil {
		return ErrNoPlaylists
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	err := fn(ctx, c.playlists)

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
// for offline browsing while forcing the next read or count check to re-fetch.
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

// patchWatchLocked updates every cached copy of item in keys and rolls up
// unwatched counts on its parent show and season when the watched flag flipped.
// Slices and structs are cloned before mutation so callers holding prior slices
// never observe concurrent writes.
func (c *Catalog) patchWatchLocked(keys []string, target media.Item, played bool) {
	loaded := make(map[string]cacheEntry, len(keys))
	changed := make(map[string]cacheEntry)
	epKey := ""
	if target.ParentID != "" {
		epKey = keyEpisodes(target.ParentID)
	}
	epKeyFound, epFlipped, anyFlipped := false, false, false

	// Pass 1: patch the item itself in every list that holds it.
	for _, k := range keys {
		e, ok := c.getLocked(k)
		if !ok {
			continue
		}
		loaded[k] = e
		out := e.Items
		cloned := false
		for i, it := range out {
			m, ok := it.(*media.Item)
			if !ok || m.ID != target.ID {
				continue
			}
			if k == epKey {
				epKeyFound = true
			}
			if m.IsPlayed == played && m.ViewOffset == 0 {
				continue
			}
			if m.IsPlayed != played {
				anyFlipped = true
				if k == epKey {
					epFlipped = true
				}
			}
			patched := *m
			patched.IsPlayed, patched.ViewOffset = played, 0
			if !cloned {
				out = slices.Clone(e.Items)
				cloned = true
			}
			out[i] = &patched
		}
		if cloned {
			e.Items = out
			changed[k] = e
		}
	}

	// Pass 2: if an episode actually flipped watched state, adjust its parent
	// show and season unwatched counts by 1. When the episode's own season list
	// is cached, trust it over older playlist caches to prevent double-counting.
	flipped := anyFlipped
	if epKeyFound {
		flipped = epFlipped
	}
	if flipped && target.ShowID != "" {
		delta := 1
		if played {
			delta = -1
		}
		for k, e := range loaded {
			out, cloned := e.Items, false
			if prior, ok := changed[k]; ok {
				out, cloned = prior.Items, true
			}
			for i, it := range out {
				var patched media.ListItem
				switch v := it.(type) {
				case *media.Show:
					if v.ID == target.ShowID {
						s := *v
						s.UnwatchedCount = adjustUnwatched(s.UnwatchedCount, delta, s.EpisodeCount)
						patched = &s
					}
				case *media.Season:
					if v.ID == target.ParentID {
						s := *v
						s.UnwatchedCount = adjustUnwatched(s.UnwatchedCount, delta, s.EpisodeCount)
						patched = &s
					}
				}
				if patched == nil {
					continue
				}
				if !cloned {
					out = slices.Clone(e.Items)
					cloned = true
				}
				out[i] = patched
			}
			if cloned {
				e.Items = out
				changed[k] = e
			}
		}
	}

	for k, e := range changed {
		c.putLocked(k, e)
	}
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

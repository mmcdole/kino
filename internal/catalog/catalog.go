// Package catalog provides cached media browsing, pagination, disk
// persistence, and server mutations reconciled with the local cache.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

const (
	// maxAge bounds how long cached results are trusted before re-fetching.
	maxAge = 5 * time.Minute

	requestTimeout = 30 * time.Second
	contentTimeout = 10 * time.Minute

	playlistCheckConcurrency = 4
)

// Catalog caches media server listings in memory and on disk and keeps the
// cache consistent across remote writes.
type Catalog struct {
	backend   Backend
	summaries SummaryBackend // nil when listings already carry synopses
	disk      *diskCache     // nil in memory-only mode

	mu      sync.Mutex // protects entries and disk reads/writes; never held across HTTP
	entries map[string]cacheEntry
	now     func() time.Time
}

// New creates a Catalog backed by backend. Pass cacheDir == "" for memory-only
// mode; if cacheDir cannot be opened, New logs a warning and falls back to
// memory-only automatically.
func New(backend Backend, cacheDir string) *Catalog {
	var disk *diskCache
	if cacheDir != "" {
		if d, err := openDiskCache(cacheDir); err == nil {
			disk = d
		} else {
			slog.Warn("cache unavailable, continuing memory-only", "error", err)
		}
	}
	summaries, _ := backend.(SummaryBackend)
	return &Catalog{
		backend:   backend,
		summaries: summaries,
		disk:      disk,
		entries:   make(map[string]cacheEntry),
		now:       time.Now,
	}
}

// SupportsShowPlaylists reports whether playlists can hold TV shows directly.
func (c *Catalog) SupportsShowPlaylists() bool { return c.backend.SupportsShowPlaylists() }

// FetchesSummaries reports whether synopses must be fetched on demand.
func (c *Catalog) FetchesSummaries() bool { return c.summaries != nil }

// Summary returns an item's synopsis, empty when it has none.
func (c *Catalog) Summary(ctx context.Context, itemID string) (string, error) {
	if c.summaries == nil {
		return "", ErrNoSummaries
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return c.summaries.Summary(ctx, itemID)
}

// ----------------------------------------------------------------------------
// Fast cache reads (memory -> disk, zero network)
// ----------------------------------------------------------------------------

func (c *Catalog) CachedLibraries() ([]media.Library, bool) {
	e, ok := c.get(keyLibraries)
	if !ok {
		return nil, false
	}
	return toLibraries(e.Items), true
}

func (c *Catalog) CachedLibraryItems(libID string) ([]media.ListItem, bool) {
	e, ok := c.get(keyLibrary(libID))
	if !ok {
		return nil, false
	}
	return e.Items, true
}

func (c *Catalog) CachedSeasons(showID string) ([]*media.Season, bool) {
	e, ok := c.get(keySeasons(showID))
	if !ok {
		return nil, false
	}
	return castItems[*media.Season](e.Items), true
}

func (c *Catalog) CachedEpisodes(seasonID string) ([]*media.Item, bool) {
	e, ok := c.get(keyEpisodes(seasonID))
	if !ok {
		return nil, false
	}
	return castItems[*media.Item](e.Items), true
}

func (c *Catalog) CachedPlaylists() ([]*media.Playlist, bool) {
	e, ok := c.get(keyPlaylists)
	if !ok {
		return nil, false
	}
	return castItems[*media.Playlist](e.Items), true
}

func (c *Catalog) CachedPlaylistItems(playlistID string) ([]media.ListItem, bool) {
	e, ok := c.get(keyPlaylist(playlistID))
	if !ok {
		return nil, false
	}
	return e.Items, true
}

// ----------------------------------------------------------------------------
// Server reads (cache-aware, persisting fresh results to memory and disk)
// ----------------------------------------------------------------------------

func (c *Catalog) Libraries(ctx context.Context, force bool) ([]media.Library, error) {
	if items, ok := c.freshItems(keyLibraries, 0, force); ok {
		return toLibraries(items), nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	libs, err := c.backend.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, keyLibraries, cacheEntry{Items: media.LibraryItems(libs), FetchedAt: c.now()})
	return libs, nil
}

func (c *Catalog) LibraryItems(ctx context.Context, lib media.Library, force bool) ([]media.ListItem, error) {
	if lib.Type == "" {
		lib.Type = media.LibraryMixed
	}
	key := keyLibrary(lib.ID)

	if items, ok := c.freshItems(key, lib.UpdatedAt, force); ok {
		return items, nil
	}

	ctx, cancel := context.WithTimeout(ctx, contentTimeout)
	defer cancel()
	items, err := fetchAll(ctx, func(ctx context.Context, offset, limit int) ([]media.ListItem, int, error) {
		return c.backend.LibraryItems(ctx, lib, offset, limit)
	}, pageSize)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, key, cacheEntry{Items: items, FetchedAt: c.now(), Version: lib.UpdatedAt})
	return items, nil
}

func (c *Catalog) Seasons(ctx context.Context, showID string, force bool) ([]*media.Season, error) {
	key := keySeasons(showID)
	if items, ok := c.freshItems(key, 0, force); ok {
		return castItems[*media.Season](items), nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := c.backend.Seasons(ctx, showID)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, key, cacheEntry{Items: media.ListItems(items), FetchedAt: c.now()})
	return items, nil
}

func (c *Catalog) Episodes(ctx context.Context, seasonID string, force bool) ([]*media.Item, error) {
	key := keyEpisodes(seasonID)
	if items, ok := c.freshItems(key, 0, force); ok {
		return castItems[*media.Item](items), nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := c.backend.Episodes(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, key, cacheEntry{Items: media.ListItems(items), FetchedAt: c.now()})
	return items, nil
}

func (c *Catalog) Playlists(ctx context.Context, force bool) ([]*media.Playlist, error) {
	if items, ok := c.freshItems(keyPlaylists, 0, force); ok {
		return castItems[*media.Playlist](items), nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := c.backend.Playlists(ctx)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, keyPlaylists, cacheEntry{Items: media.ListItems(items), FetchedAt: c.now()})
	return items, nil
}

func (c *Catalog) PlaylistItems(ctx context.Context, playlistID string, force bool) ([]media.ListItem, error) {
	key := keyPlaylist(playlistID)
	if items, ok := c.freshItems(key, 0, force); ok {
		return items, nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := c.backend.PlaylistItems(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, key, cacheEntry{Items: items, FetchedAt: c.now()})
	return items, nil
}

// PlaylistMembership records whether an item belongs to an editable playlist.
type PlaylistMembership struct {
	Playlist *media.Playlist
	Contains bool
}

// PlaylistMemberships checks editable playlists in server order. Fetch every
// list fresh and return no results if any membership is unknown.
func (c *Catalog) PlaylistMemberships(ctx context.Context, itemID string) ([]PlaylistMembership, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	all, err := c.Playlists(ctx, true)
	if err != nil {
		return nil, err
	}
	rows := make([]PlaylistMembership, 0, len(all))
	for _, pl := range all {
		if pl.CanEdit() {
			rows = append(rows, PlaylistMembership{Playlist: pl})
		}
	}

	// Each worker owns the result and error at its index until Wait returns.
	var wg sync.WaitGroup
	failures := make([]error, len(rows))
	slots := make(chan struct{}, playlistCheckConcurrency)
	for i := range rows {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			pl := rows[i].Playlist
			items, err := c.PlaylistItems(ctx, pl.ID, true)
			if err != nil {
				failures[i] = fmt.Errorf("playlist %q: %w", pl.Title, err)
				return
			}
			rows[i].Contains = slices.ContainsFunc(items, func(it media.ListItem) bool { return it.GetID() == itemID })
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	return rows, nil
}

// ----------------------------------------------------------------------------
// Cache keys, freshness, and typed conversions
// ----------------------------------------------------------------------------

const (
	keyLibraries = "libraries"
	keyPlaylists = "playlists"
)

func keyLibrary(libID string) string       { return "library:" + libID }
func keySeasons(showID string) string      { return "seasons:" + showID }
func keyEpisodes(seasonID string) string   { return "episodes:" + seasonID }
func keyPlaylist(playlistID string) string { return "playlist:" + playlistID }

func (c *Catalog) freshItems(key string, version int64, force bool) ([]media.ListItem, bool) {
	if force {
		return nil, false
	}
	e, ok := c.get(key)
	if !ok || e.FetchedAt.IsZero() || (version != 0 && e.Version != version) {
		return nil, false
	}
	age := c.now().Sub(e.FetchedAt)
	return e.Items, age >= 0 && age < maxAge
}

func toLibraries(items []media.ListItem) []media.Library {
	out := make([]media.Library, 0, len(items))
	for _, it := range items {
		if v, ok := it.(*media.Library); ok {
			out = append(out, *v)
		}
	}
	return out
}

func castItems[T any](items []media.ListItem) []T {
	out := make([]T, 0, len(items))
	for _, it := range items {
		if v, ok := it.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

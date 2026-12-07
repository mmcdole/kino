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
	// maxAge bounds how long cached browse results are trusted before re-fetching.
	maxAge = 5 * time.Minute

	// contentMaxAge bounds how long a library's cached item list can be validated
	// with an item-count check alone instead of downloading every page again.
	contentMaxAge = 24 * time.Hour

	requestTimeout = 30 * time.Second
	contentTimeout = 10 * time.Minute

	playlistCheckConcurrency = 4
)

// FetchOptions controls how LibraryItems uses the cache and reports pagination.
type FetchOptions struct {
	Force      bool                     // bypass cache and fetch from the server
	CountCheck bool                     // validate cached items via LibraryItemCount when <24h old
	OnProgress func(loaded, total int)  // optional pagination progress callback
}

// Catalog caches media server listings in memory and on disk and keeps the
// cache consistent across remote writes.
type Catalog struct {
	backend   Backend
	playlists PlaylistBackend // nil when the server has none
	summaries SummaryBackend  // nil when listings already carry synopses
	disk      *diskCache      // nil in memory-only mode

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
	playlists, _ := backend.(PlaylistBackend)
	summaries, _ := backend.(SummaryBackend)
	return &Catalog{
		backend:   backend,
		playlists: playlists,
		summaries: summaries,
		disk:      disk,
		entries:   make(map[string]cacheEntry),
		now:       time.Now,
	}
}

// HasPlaylists reports whether the server supports playlists.
func (c *Catalog) HasPlaylists() bool { return c.playlists != nil }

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

func (c *Catalog) CachedPlaylistItems(playlistID string) ([]*media.Item, bool) {
	e, ok := c.get(keyPlaylist(playlistID))
	if !ok {
		return nil, false
	}
	return castItems[*media.Item](e.Items), true
}

// ----------------------------------------------------------------------------
// Server reads (cache-aware, persisting fresh results to memory and disk)
// ----------------------------------------------------------------------------

func (c *Catalog) Libraries(ctx context.Context, force bool) ([]media.Library, error) {
	if !force {
		if e, ok := c.get(keyLibraries); ok && c.fresh(e, 0) {
			return toLibraries(e.Items), nil
		}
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

func (c *Catalog) LibraryItems(ctx context.Context, lib media.Library, opts FetchOptions) ([]media.ListItem, error) {
	libType := lib.Type
	if libType == "" {
		libType = media.LibraryMixed
	}
	key := keyLibrary(lib.ID)

	if !opts.Force {
		if e, ok := c.get(key); ok {
			if !opts.CountCheck && c.fresh(e, lib.UpdatedAt) {
				return e.Items, nil
			}
			if opts.CountCheck && c.younger(e, lib.UpdatedAt, contentMaxAge) {
				countCtx, cancel := context.WithTimeout(ctx, requestTimeout)
				count, err := c.backend.LibraryItemCount(countCtx, lib.ID, libType)
				cancel()
				if err != nil {
					return nil, err
				}
				if count == len(e.Items) {
					// Count matched: keep existing FetchedAt so opening the library
					// after maxAge still refreshes watch state.
					return e.Items, nil
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(ctx, contentTimeout)
	defer cancel()
	items, err := fetchAll(ctx, func(ctx context.Context, offset, limit int) ([]media.ListItem, int, error) {
		return c.backend.LibraryItems(ctx, lib.ID, libType, offset, limit)
	}, pageSize, opts.OnProgress)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, key, cacheEntry{Items: items, FetchedAt: c.now(), Version: lib.UpdatedAt})
	return items, nil
}

func (c *Catalog) Seasons(ctx context.Context, showID string, force bool) ([]*media.Season, error) {
	key := keySeasons(showID)
	if !force {
		if e, ok := c.get(key); ok && c.fresh(e, 0) {
			return castItems[*media.Season](e.Items), nil
		}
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
	if !force {
		if e, ok := c.get(key); ok && c.fresh(e, 0) {
			return castItems[*media.Item](e.Items), nil
		}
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
	if c.playlists == nil {
		return nil, ErrNoPlaylists
	}
	if !force {
		if e, ok := c.get(keyPlaylists); ok && c.fresh(e, 0) {
			return castItems[*media.Playlist](e.Items), nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := c.playlists.Playlists(ctx)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, keyPlaylists, cacheEntry{Items: media.ListItems(items), FetchedAt: c.now()})
	return items, nil
}

func (c *Catalog) PlaylistItems(ctx context.Context, playlistID string, force bool) ([]*media.Item, error) {
	if c.playlists == nil {
		return nil, ErrNoPlaylists
	}
	key := keyPlaylist(playlistID)
	if !force {
		if e, ok := c.get(key); ok && c.fresh(e, 0) {
			return castItems[*media.Item](e.Items), nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := c.playlists.PlaylistItems(ctx, playlistID)
	if err != nil {
		return nil, err
	}
	c.putIfLive(ctx, key, cacheEntry{Items: media.ListItems(items), FetchedAt: c.now()})
	return items, nil
}

// CheckPlaylists returns every playlist and whether each contains itemID.
// Every playlist is fetched fresh from the server so stale caches never mask membership.
func (c *Catalog) CheckPlaylists(ctx context.Context, itemID string) ([]*media.Playlist, map[string]bool, error) {
	if c.playlists == nil {
		return nil, nil, ErrNoPlaylists
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	playlists, err := c.Playlists(ctx, true)
	if err != nil {
		return nil, nil, err
	}

	contains := make(map[string]bool, len(playlists))
	var (
		mu       sync.Mutex
		failures []error
		wg       sync.WaitGroup
		slots    = make(chan struct{}, playlistCheckConcurrency)
	)
	for _, pl := range playlists {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			items, err := c.PlaylistItems(ctx, pl.ID, true)
			present := slices.ContainsFunc(items, func(it *media.Item) bool { return it.ID == itemID })
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failures = append(failures, fmt.Errorf("playlist %q: %w", pl.Title, err))
				return
			}
			contains[pl.ID] = present
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	if len(failures) > 0 {
		return nil, nil, errors.Join(failures...)
	}
	return playlists, contains, nil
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

func (c *Catalog) fresh(e cacheEntry, version int64) bool {
	return c.younger(e, version, maxAge)
}

func (c *Catalog) younger(e cacheEntry, version int64, limit time.Duration) bool {
	if e.FetchedAt.IsZero() {
		return false
	}
	age := c.now().Sub(e.FetchedAt)
	if age < 0 || age >= limit {
		return false
	}
	return version == 0 || e.Version == version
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

package catalog

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

type stubBackend struct {
	libraries     func(context.Context) ([]media.Library, error)
	items         func(ctx context.Context, lib media.Library, offset, limit int) ([]media.ListItem, int, error)
	seasons       func(ctx context.Context, showID string) ([]*media.Season, error)
	episodes      func(ctx context.Context, seasonID string) ([]*media.Item, error)
	setWatch      func(ctx context.Context, itemID string, played bool) error
	playlists     func(context.Context) ([]*media.Playlist, error)
	playlistItems func(ctx context.Context, playlistID string) ([]media.ListItem, error)
	create        func(ctx context.Context, title, itemID string) error
	add           func(ctx context.Context, playlistID, itemID string) error
	remove        func(ctx context.Context, playlistID, itemID string) error
	del           func(ctx context.Context, playlistID string) error
}

func (b *stubBackend) Libraries(ctx context.Context) ([]media.Library, error) {
	if b.libraries == nil {
		return nil, nil
	}
	return b.libraries(ctx)
}

func (b *stubBackend) LibraryItems(ctx context.Context, lib media.Library, offset, limit int) ([]media.ListItem, int, error) {
	if b.items == nil {
		return nil, 0, nil
	}
	return b.items(ctx, lib, offset, limit)
}

func (b *stubBackend) Seasons(ctx context.Context, showID string) ([]*media.Season, error) {
	if b.seasons == nil {
		return nil, nil
	}
	return b.seasons(ctx, showID)
}

func (b *stubBackend) Episodes(ctx context.Context, seasonID string) ([]*media.Item, error) {
	if b.episodes == nil {
		return nil, nil
	}
	return b.episodes(ctx, seasonID)
}

func (b *stubBackend) SetWatched(ctx context.Context, itemID string, played bool) error {
	if b.setWatch == nil {
		return nil
	}
	return b.setWatch(ctx, itemID, played)
}

func (b *stubBackend) SupportsShowPlaylists() bool { return false }

func (b *stubBackend) Playlists(ctx context.Context) ([]*media.Playlist, error) {
	if b.playlists == nil {
		return nil, nil
	}
	return b.playlists(ctx)
}

func (b *stubBackend) PlaylistItems(ctx context.Context, id string) ([]media.ListItem, error) {
	if b.playlistItems == nil {
		return nil, nil
	}
	return b.playlistItems(ctx, id)
}

func (b *stubBackend) CreatePlaylist(ctx context.Context, title, itemID string) error {
	if b.create == nil {
		return nil
	}
	return b.create(ctx, title, itemID)
}

func (b *stubBackend) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	if b.add == nil {
		return nil
	}
	return b.add(ctx, playlistID, itemID)
}

func (b *stubBackend) RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error {
	if b.remove == nil {
		return nil
	}
	return b.remove(ctx, playlistID, itemID)
}

func (b *stubBackend) DeletePlaylist(ctx context.Context, playlistID string) error {
	if b.del == nil {
		return nil
	}
	return b.del(ctx, playlistID)
}

type stubSummaryBackend struct {
	stubBackend
	summary func(ctx context.Context, itemID string) (string, error)
}

func (b *stubSummaryBackend) Summary(ctx context.Context, itemID string) (string, error) {
	return b.summary(ctx, itemID)
}

func TestReadsUseFreshCacheAndRespectForceAndTTL(t *testing.T) {
	var libCalls, seasonCalls, epCalls atomic.Int32
	b := &stubBackend{
		libraries: func(context.Context) ([]media.Library, error) {
			libCalls.Add(1)
			return []media.Library{{ID: "1", Name: "Movies", Type: media.LibraryMovie}}, nil
		},
		seasons: func(context.Context, string) ([]*media.Season, error) {
			seasonCalls.Add(1)
			return []*media.Season{{ID: "s1", ShowID: "show1", Title: "Season 1"}}, nil
		},
		episodes: func(context.Context, string) ([]*media.Item, error) {
			epCalls.Add(1)
			return []*media.Item{{ID: "e1", Title: "Pilot", Type: media.TypeEpisode}}, nil
		},
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cat := New(b, t.TempDir())
	cat.now = func() time.Time { return now }
	ctx := context.Background()

	if _, ok := cat.CachedLibraries(); ok {
		t.Fatal("expected cache miss before first fetch")
	}

	libs, err := cat.Libraries(ctx, false)
	if err != nil || len(libs) != 1 || libCalls.Load() != 1 {
		t.Fatalf("Libraries = (%v, %v) calls=%d", libs, err, libCalls.Load())
	}
	// Second read within TTL hits cache.
	if libs, err := cat.Libraries(ctx, false); err != nil || len(libs) != 1 || libCalls.Load() != 1 {
		t.Fatalf("cached Libraries = (%v, %v) calls=%d", libs, err, libCalls.Load())
	}
	// Force bypasses cache.
	if _, err := cat.Libraries(ctx, true); err != nil || libCalls.Load() != 2 {
		t.Fatalf("forced Libraries calls=%d err=%v", libCalls.Load(), err)
	}
	// Advancing past maxAge triggers a fresh fetch.
	now = now.Add(maxAge + time.Second)
	if _, err := cat.Libraries(ctx, false); err != nil || libCalls.Load() != 3 {
		t.Fatalf("expired Libraries calls=%d err=%v", libCalls.Load(), err)
	}

	// Seasons and Episodes follow the same cache + force rules.
	if seasons, err := cat.Seasons(ctx, "show1", false); err != nil || len(seasons) != 1 {
		t.Fatalf("Seasons = (%v, %v)", seasons, err)
	}
	if _, err := cat.Seasons(ctx, "show1", false); err != nil || seasonCalls.Load() != 1 {
		t.Fatalf("cached Seasons calls=%d err=%v", seasonCalls.Load(), err)
	}
	if eps, err := cat.Episodes(ctx, "s1", false); err != nil || len(eps) != 1 {
		t.Fatalf("Episodes = (%v, %v)", eps, err)
	}
	if _, err := cat.Episodes(ctx, "s1", false); err != nil || epCalls.Load() != 1 {
		t.Fatalf("cached Episodes calls=%d err=%v", epCalls.Load(), err)
	}
}

func TestLibraryItemsTTLForceAndVersionInvalidation(t *testing.T) {
	var fetches atomic.Int32
	serverCount := 2
	b := &stubBackend{
		items: func(_ context.Context, _ media.Library, offset, limit int) ([]media.ListItem, int, error) {
			fetches.Add(1)
			if offset > 0 {
				return nil, serverCount, nil
			}
			out := make([]media.ListItem, serverCount)
			for i := range serverCount {
				out[i] = &media.Item{ID: string(rune('a' + i)), Title: "Movie"}
			}
			return out, serverCount, nil
		},
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cat := New(b, t.TempDir())
	cat.now = func() time.Time { return now }
	ctx := context.Background()
	lib := media.Library{ID: "movies", Type: media.LibraryMovie, UpdatedAt: 100}

	// Cold fetch populates cache.
	items, err := cat.LibraryItems(ctx, lib, false)
	if err != nil || len(items) != 2 || fetches.Load() != 1 {
		t.Fatalf("initial fetch = (%d, %v) fetches=%d", len(items), err, fetches.Load())
	}

	// Within TTL hits cache.
	items, err = cat.LibraryItems(ctx, lib, false)
	if err != nil || len(items) != 2 || fetches.Load() != 1 {
		t.Fatalf("cached fetch = (%d, %v) fetches=%d", len(items), err, fetches.Load())
	}

	// Server UpdatedAt bump bypasses fresh cache.
	lib.UpdatedAt = 200
	serverCount = 3
	items, err = cat.LibraryItems(ctx, lib, false)
	if err != nil || len(items) != 3 || fetches.Load() != 2 {
		t.Fatalf("version bump did not refresh: items=%d fetches=%d err=%v", len(items), fetches.Load(), err)
	}

	// Past maxAge triggers fresh fetch.
	now = now.Add(maxAge + time.Second)
	items, err = cat.LibraryItems(ctx, lib, false)
	if err != nil || len(items) != 3 || fetches.Load() != 3 {
		t.Fatalf("expired cache did not refresh: fetches=%d err=%v", fetches.Load(), err)
	}

	// Force bypasses fresh cache.
	if _, err := cat.LibraryItems(ctx, lib, true); err != nil || fetches.Load() != 4 {
		t.Fatalf("forced refresh failed: fetches=%d err=%v", fetches.Load(), err)
	}
}

func TestPlaylistMembershipsSkipsSmartListsAndFailsOnPartialError(t *testing.T) {
	var calls atomic.Int32
	b := &stubBackend{
		playlists: func(context.Context) ([]*media.Playlist, error) {
			return []*media.Playlist{
				{ID: "p1", Title: "One"},
				{ID: "p2", Title: "Two"},
				{ID: "smart1", Title: "Unwatched", Smart: true},
			}, nil
		},
		playlistItems: func(_ context.Context, id string) ([]media.ListItem, error) {
			calls.Add(1)
			if id == "p1" {
				return []media.ListItem{&media.Item{ID: "movie"}}, nil
			}
			return []media.ListItem{&media.Item{ID: "other"}}, nil
		},
	}

	cat := New(b, "")
	// Seed a fresh empty cache for p1; PlaylistMemberships must still ask the server.
	cat.put(keyPlaylist("p1"), cacheEntry{FetchedAt: time.Now()})

	rows, err := cat.PlaylistMemberships(context.Background(), "movie")
	if err != nil || len(rows) != 2 || rows[0].Playlist.ID != "p1" || !rows[0].Contains ||
		rows[1].Playlist.ID != "p2" || rows[1].Contains || calls.Load() != 2 {
		t.Fatalf("PlaylistMemberships = (%v, %v) calls=%d", rows, err, calls.Load())
	}

	// Partial failure must fail the whole check rather than reporting unknown as absent.
	b.playlistItems = func(_ context.Context, id string) ([]media.ListItem, error) {
		if id == "p2" {
			return nil, media.ErrAuthFailed
		}
		return []media.ListItem{&media.Item{ID: "movie"}}, nil
	}
	rows, err = cat.PlaylistMemberships(context.Background(), "movie")
	if !errors.Is(err, media.ErrAuthFailed) || rows != nil {
		t.Fatalf("incomplete check succeeded: rows=%v err=%v", rows, err)
	}
}

func TestPlaylistMembershipsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cat := New(&stubBackend{
		playlists: func(context.Context) ([]*media.Playlist, error) {
			return []*media.Playlist{{ID: "queue"}}, nil
		},
		playlistItems: func(context.Context, string) ([]media.ListItem, error) {
			cancel()
			return nil, nil
		},
	}, "")
	if rows, err := cat.PlaylistMemberships(ctx, "movie"); rows != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check returned %v, %v", rows, err)
	}
}

func TestPlaylistServerErrors(t *testing.T) {
	cat := New(&stubBackend{
		playlists: func(context.Context) ([]*media.Playlist, error) {
			return nil, media.ErrAuthFailed
		},
		create: func(context.Context, string, string) error {
			return media.ErrAuthFailed
		},
	}, "")
	if _, err := cat.Playlists(t.Context(), false); !errors.Is(err, media.ErrAuthFailed) {
		t.Fatalf("Playlists err = %v, want ErrAuthFailed", err)
	}
	if err := cat.CreatePlaylist(t.Context(), "x", "m1"); !errors.Is(err, media.ErrAuthFailed) {
		t.Fatalf("CreatePlaylist err = %v, want ErrAuthFailed", err)
	}
}

func TestOptionalSummaries(t *testing.T) {
	cat := New(&stubBackend{}, "")
	if cat.FetchesSummaries() {
		t.Fatal("FetchesSummaries should be false")
	}
	if _, err := cat.Summary(context.Background(), "m"); !errors.Is(err, ErrNoSummaries) {
		t.Fatalf("Summary err = %v, want ErrNoSummaries", err)
	}

	sumCat := New(&stubSummaryBackend{
		summary: func(_ context.Context, id string) (string, error) { return "about " + id, nil },
	}, "")
	if !sumCat.FetchesSummaries() {
		t.Fatal("FetchesSummaries should be true")
	}
	if got, err := sumCat.Summary(context.Background(), "m1"); err != nil || got != "about m1" {
		t.Fatalf("Summary = (%q, %v)", got, err)
	}
}

func (c *Catalog) put(key string, e cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, e)
}

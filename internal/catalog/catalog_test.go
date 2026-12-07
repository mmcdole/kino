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
	libraries func(context.Context) ([]media.Library, error)
	items     func(ctx context.Context, libID string, libType media.LibraryType, offset, limit int) ([]media.ListItem, int, error)
	count     func(ctx context.Context, libID string, libType media.LibraryType) (int, error)
	seasons   func(ctx context.Context, showID string) ([]*media.Season, error)
	episodes  func(ctx context.Context, seasonID string) ([]*media.Item, error)
	setWatch  func(ctx context.Context, itemID string, played bool) error
}

func (b *stubBackend) Libraries(ctx context.Context) ([]media.Library, error) {
	if b.libraries == nil {
		return nil, nil
	}
	return b.libraries(ctx)
}

func (b *stubBackend) LibraryItems(ctx context.Context, libID string, libType media.LibraryType, offset, limit int) ([]media.ListItem, int, error) {
	if b.items == nil {
		return nil, 0, nil
	}
	return b.items(ctx, libID, libType, offset, limit)
}

func (b *stubBackend) LibraryItemCount(ctx context.Context, libID string, libType media.LibraryType) (int, error) {
	if b.count == nil {
		return 0, errors.New("count unsupported")
	}
	return b.count(ctx, libID, libType)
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

type stubPlaylistBackend struct {
	stubBackend
	playlists     func(context.Context) ([]*media.Playlist, error)
	playlistItems func(ctx context.Context, playlistID string) ([]*media.Item, error)
	create        func(ctx context.Context, title, itemID string) error
	add           func(ctx context.Context, playlistID, itemID string) error
	remove        func(ctx context.Context, playlistID, itemID string) error
	del           func(ctx context.Context, playlistID string) error
}

func (b *stubPlaylistBackend) Playlists(ctx context.Context) ([]*media.Playlist, error) {
	if b.playlists == nil {
		return nil, nil
	}
	return b.playlists(ctx)
}

func (b *stubPlaylistBackend) PlaylistItems(ctx context.Context, id string) ([]*media.Item, error) {
	if b.playlistItems == nil {
		return nil, nil
	}
	return b.playlistItems(ctx, id)
}

func (b *stubPlaylistBackend) CreatePlaylist(ctx context.Context, title, itemID string) error {
	if b.create == nil {
		return nil
	}
	return b.create(ctx, title, itemID)
}

func (b *stubPlaylistBackend) AddToPlaylist(ctx context.Context, playlistID, itemID string) error {
	if b.add == nil {
		return nil
	}
	return b.add(ctx, playlistID, itemID)
}

func (b *stubPlaylistBackend) RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error {
	if b.remove == nil {
		return nil
	}
	return b.remove(ctx, playlistID, itemID)
}

func (b *stubPlaylistBackend) DeletePlaylist(ctx context.Context, playlistID string) error {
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

func TestLibraryItemsCountCheckAndVersionInvalidation(t *testing.T) {
	var fetches, countCalls atomic.Int32
	serverCount := 2
	b := &stubBackend{
		count: func(context.Context, string, media.LibraryType) (int, error) {
			countCalls.Add(1)
			return serverCount, nil
		},
		items: func(_ context.Context, _ string, _ media.LibraryType, offset, limit int) ([]media.ListItem, int, error) {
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
	var lastLoaded, lastTotal int
	items, err := cat.LibraryItems(ctx, lib, FetchOptions{
		OnProgress: func(loaded, total int) { lastLoaded, lastTotal = loaded, total },
	})
	if err != nil || len(items) != 2 || fetches.Load() != 1 || lastLoaded != 2 || lastTotal != 2 {
		t.Fatalf("initial fetch = (%d, %v) fetches=%d progress=(%d/%d)", len(items), err, fetches.Load(), lastLoaded, lastTotal)
	}

	// Past maxAge (5m) but within contentMaxAge (24h): CountCheck trusts matching count without re-fetching.
	now = now.Add(time.Hour)
	items, err = cat.LibraryItems(ctx, lib, FetchOptions{CountCheck: true})
	if err != nil || len(items) != 2 || countCalls.Load() != 1 || fetches.Load() != 1 {
		t.Fatalf("count check = (%d, %v) counts=%d fetches=%d", len(items), err, countCalls.Load(), fetches.Load())
	}

	// Opening the library directly (CountCheck=false) still refreshes because maxAge passed
	// and count check did not advance FetchedAt.
	items, err = cat.LibraryItems(ctx, lib, FetchOptions{})
	if err != nil || len(items) != 2 || fetches.Load() != 2 {
		t.Fatalf("browse after count check did not refresh: fetches=%d err=%v", fetches.Load(), err)
	}

	// Count mismatch triggers full fetch.
	serverCount = 3
	now = now.Add(time.Hour)
	items, err = cat.LibraryItems(ctx, lib, FetchOptions{CountCheck: true})
	if err != nil || len(items) != 3 || fetches.Load() != 3 {
		t.Fatalf("count mismatch = (%d, %v) fetches=%d", len(items), err, fetches.Load())
	}

	// Server UpdatedAt bump bypasses even fresh cache.
	lib.UpdatedAt = 200
	items, err = cat.LibraryItems(ctx, lib, FetchOptions{})
	if err != nil || len(items) != 3 || fetches.Load() != 4 {
		t.Fatalf("version bump did not refresh: fetches=%d err=%v", fetches.Load(), err)
	}

	// Past contentMaxAge (24h): CountCheck skips count and does full fetch.
	now = now.Add(contentMaxAge + time.Minute)
	beforeCounts := countCalls.Load()
	_, err = cat.LibraryItems(ctx, lib, FetchOptions{CountCheck: true})
	if err != nil || countCalls.Load() != beforeCounts || fetches.Load() != 5 {
		t.Fatalf("stale >24h should skip count check: counts=%d fetches=%d err=%v", countCalls.Load(), fetches.Load(), err)
	}
}

func TestCheckPlaylistsAlwaysFetchesFreshAndFailsOnPartialError(t *testing.T) {
	var calls atomic.Int32
	b := &stubPlaylistBackend{
		playlists: func(context.Context) ([]*media.Playlist, error) {
			return []*media.Playlist{{ID: "p1", Title: "One"}, {ID: "p2", Title: "Two"}}, nil
		},
		playlistItems: func(_ context.Context, id string) ([]*media.Item, error) {
			calls.Add(1)
			if id == "p1" {
				return []*media.Item{{ID: "movie"}}, nil
			}
			return []*media.Item{{ID: "other"}}, nil
		},
	}

	cat := New(b, "")
	// Seed a fresh empty cache for p1; CheckPlaylists must still ask the server.
	cat.put(keyPlaylist("p1"), cacheEntry{FetchedAt: time.Now()})

	pls, contains, err := cat.CheckPlaylists(context.Background(), "movie")
	if err != nil || len(pls) != 2 || !contains["p1"] || contains["p2"] || calls.Load() != 2 {
		t.Fatalf("CheckPlaylists = (%v, %v, %v) calls=%d", pls, contains, err, calls.Load())
	}

	// Partial failure must fail the whole check rather than reporting unknown as absent.
	b.playlistItems = func(_ context.Context, id string) ([]*media.Item, error) {
		if id == "p2" {
			return nil, media.ErrAuthFailed
		}
		return []*media.Item{{ID: "movie"}}, nil
	}
	_, contains, err = cat.CheckPlaylists(context.Background(), "movie")
	if !errors.Is(err, media.ErrAuthFailed) || contains != nil {
		t.Fatalf("incomplete check succeeded: contains=%v err=%v", contains, err)
	}
}

func TestOptionalCapabilities(t *testing.T) {
	cat := New(&stubBackend{}, "")
	if cat.HasPlaylists() {
		t.Fatal("HasPlaylists should be false")
	}
	if cat.FetchesSummaries() {
		t.Fatal("FetchesSummaries should be false")
	}
	if _, err := cat.Playlists(context.Background(), false); !errors.Is(err, ErrNoPlaylists) {
		t.Fatalf("Playlists err = %v, want ErrNoPlaylists", err)
	}
	if err := cat.CreatePlaylist(context.Background(), "x", ""); !errors.Is(err, ErrNoPlaylists) {
		t.Fatalf("CreatePlaylist err = %v, want ErrNoPlaylists", err)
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

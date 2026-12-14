package catalog

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

func TestSetWatchedPatchesItemParentsAndPlaylistsIdempotently(t *testing.T) {
	dir := t.TempDir()
	cat := New(&stubBackend{}, dir)
	fetchedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	ep := media.Item{
		ID: "ep1", Title: "Pilot", Type: media.TypeEpisode,
		ShowID: "show1", ParentID: "s1", ViewOffset: 5 * time.Minute,
	}
	cat.put(keyLibraries, cacheEntry{
		Items:     []media.ListItem{&media.Library{ID: "shows", Type: media.LibraryShow}},
		FetchedAt: fetchedAt,
	})
	cat.put(keyLibrary("shows"), cacheEntry{
		Items:     []media.ListItem{&media.Show{ID: "show1", EpisodeCount: 10, UnwatchedCount: 5}},
		FetchedAt: fetchedAt,
		Version:   7,
	})
	cat.put(keySeasons("show1"), cacheEntry{
		Items:     []media.ListItem{&media.Season{ID: "s1", ShowID: "show1", EpisodeCount: 10, UnwatchedCount: 5}},
		FetchedAt: fetchedAt,
	})
	cat.put(keyEpisodes("s1"), cacheEntry{
		Items:     []media.ListItem{&ep},
		FetchedAt: fetchedAt,
	})
	cat.put(keyPlaylists, cacheEntry{
		Items:     []media.ListItem{&media.Playlist{ID: "p1", Title: "Queue"}},
		FetchedAt: fetchedAt,
	})
	cat.put(keyPlaylist("p1"), cacheEntry{
		Items:     []media.ListItem{&ep},
		FetchedAt: fetchedAt,
	})

	// Mark watched twice: second call must not double-decrement parent counts.
	ctx := context.Background()
	if err := cat.SetWatched(ctx, ep, true); err != nil {
		t.Fatal(err)
	}
	if err := cat.SetWatched(ctx, ep, true); err != nil {
		t.Fatal(err)
	}

	eps, _ := cat.CachedEpisodes("s1")
	if !eps[0].IsPlayed || eps[0].ViewOffset != 0 {
		t.Fatalf("episode not patched: %+v", eps[0])
	}
	plItems, _ := cat.CachedPlaylistItems("p1")
	if !plItems[0].(*media.Item).IsPlayed || plItems[0].(*media.Item).ViewOffset != 0 {
		t.Fatalf("playlist copy not patched: %+v", plItems[0])
	}
	seasons, _ := cat.CachedSeasons("show1")
	if seasons[0].UnwatchedCount != 4 {
		t.Fatalf("season unwatched = %d, want 4", seasons[0].UnwatchedCount)
	}
	shows, _ := cat.CachedLibraryItems("shows")
	if shows[0].(*media.Show).UnwatchedCount != 4 {
		t.Fatalf("show unwatched = %d, want 4", shows[0].(*media.Show).UnwatchedCount)
	}
	// Local patch must preserve FetchedAt and Version on disk.
	freshCat := New(&stubBackend{}, dir)
	diskEntry, ok := freshCat.get(keyLibrary("shows"))
	if !ok || !diskEntry.FetchedAt.Equal(fetchedAt) || diskEntry.Version != 7 || diskEntry.Items[0].(*media.Show).UnwatchedCount != 4 {
		t.Fatalf("disk state mismatch: ok=%v entry=%+v", ok, diskEntry)
	}

	// Mark unwatched restores parent counts.
	if err := cat.SetWatched(ctx, ep, false); err != nil {
		t.Fatal(err)
	}
	seasons, _ = cat.CachedSeasons("show1")
	shows, _ = cat.CachedLibraryItems("shows")
	if seasons[0].UnwatchedCount != 5 || shows[0].(*media.Show).UnwatchedCount != 5 {
		t.Fatalf("unwatch did not restore counts: season=%d show=%d", seasons[0].UnwatchedCount, shows[0].(*media.Show).UnwatchedCount)
	}
}

func TestSetWatchedFailureExpiresCacheAndForcesNextFetch(t *testing.T) {
	var fetches atomic.Int32
	b := &stubBackend{
		setWatch: func(context.Context, string, bool) error { return media.ErrServerOffline },
		items: func(context.Context, media.Library, int, int) ([]media.ListItem, int, error) {
			fetches.Add(1)
			return []media.ListItem{&media.Item{ID: "m1", IsPlayed: true}}, 1, nil
		},
	}

	cat := New(b, t.TempDir())
	lib := media.Library{ID: "movies", Type: media.LibraryMovie}
	cat.put(keyLibrary("movies"), cacheEntry{
		Items:     []media.ListItem{&media.Item{ID: "m1", LibraryID: "movies", IsPlayed: false}},
		FetchedAt: time.Now(),
	})

	err := cat.SetWatched(context.Background(), media.Item{ID: "m1", LibraryID: "movies"}, true)
	if !errors.Is(err, media.ErrServerOffline) {
		t.Fatalf("err = %v, want ErrServerOffline", err)
	}
	// Cached item remains readable for offline browsing.
	if cached, ok := cat.CachedLibraryItems("movies"); !ok || len(cached) != 1 {
		t.Fatalf("failed write deleted offline cache: %v %v", cached, ok)
	}
	// Next read must fetch fresh from the server.
	items, err := cat.LibraryItems(context.Background(), lib, false)
	if err != nil || fetches.Load() != 1 || !items[0].(*media.Item).IsPlayed {
		t.Fatalf("expired cache bypassed full fetch: fetches=%d items=%+v err=%v", fetches.Load(), items, err)
	}
}

func TestPlaylistWritesExpireCachedPlaylists(t *testing.T) {
	var plCalls, itemCalls atomic.Int32
	b := &stubBackend{
		playlists: func(context.Context) ([]*media.Playlist, error) {
			plCalls.Add(1)
			return []*media.Playlist{{ID: "p1", Title: "Updated"}}, nil
		},
		playlistItems: func(context.Context, string) ([]media.ListItem, error) {
			itemCalls.Add(1)
			return []media.ListItem{&media.Item{ID: "m1"}}, nil
		},
	}

	cat := New(b, t.TempDir())
	ctx := context.Background()
	cat.put(keyPlaylists, cacheEntry{Items: []media.ListItem{&media.Playlist{ID: "p1", Title: "Old"}}, FetchedAt: time.Now()})
	cat.put(keyPlaylist("p1"), cacheEntry{Items: []media.ListItem{}, FetchedAt: time.Now()})

	if err := cat.AddToPlaylist(ctx, "p1", "m1"); err != nil {
		t.Fatal(err)
	}
	pls, err := cat.Playlists(ctx, false)
	if err != nil || plCalls.Load() != 1 || pls[0].Title != "Updated" {
		t.Fatalf("Playlists after AddToPlaylist = (%+v, %v) calls=%d", pls, err, plCalls.Load())
	}
	items, err := cat.PlaylistItems(ctx, "p1", false)
	if err != nil || itemCalls.Load() != 1 || len(items) != 1 {
		t.Fatalf("PlaylistItems after AddToPlaylist = (%+v, %v) calls=%d", items, err, itemCalls.Load())
	}

	// DeletePlaylist removes the playlist's cached items from memory and disk.
	if err := cat.DeletePlaylist(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.CachedPlaylistItems("p1"); ok {
		t.Fatal("deleted playlist remained cached")
	}
}

func TestSetWatchedFallbackForNonLibraryIDAndStalePlaylistGuard(t *testing.T) {
	cat := New(&stubBackend{}, t.TempDir())
	now := time.Now()

	cat.put(keyLibraries, cacheEntry{
		Items:     []media.ListItem{&media.Library{ID: "shows", Type: media.LibraryShow}},
		FetchedAt: now,
	})
	cat.put(keyLibrary("shows"), cacheEntry{
		Items:     []media.ListItem{&media.Show{ID: "show1", EpisodeCount: 10, UnwatchedCount: 4}},
		FetchedAt: now,
	})
	cat.put(keySeasons("show1"), cacheEntry{
		Items:     []media.ListItem{&media.Season{ID: "s1", ShowID: "show1", EpisodeCount: 10, UnwatchedCount: 4}},
		FetchedAt: now,
	})
	// Authoritative episodes list already has ep1 watched; stale playlist still has IsPlayed=false.
	cat.put(keyEpisodes("s1"), cacheEntry{
		Items:     []media.ListItem{&media.Item{ID: "ep1", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1", IsPlayed: true}},
		FetchedAt: now,
	})
	cat.put(keyPlaylists, cacheEntry{
		Items:     []media.ListItem{&media.Playlist{ID: "p1", Title: "Queue"}},
		FetchedAt: now,
	})
	cat.put(keyPlaylist("p1"), cacheEntry{
		Items:     []media.ListItem{&media.Item{ID: "ep1", LibraryID: "0", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1", IsPlayed: false}},
		FetchedAt: now,
	})

	// Marking already-watched ep1 watched again (even with bogus LibraryID "0" from Plex playlist)
	// must patch the stale playlist copy WITHOUT double-decrementing parent unwatched counts.
	ep := media.Item{ID: "ep1", LibraryID: "0", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1"}
	if err := cat.SetWatched(context.Background(), ep, true); err != nil {
		t.Fatal(err)
	}
	plItems, _ := cat.CachedPlaylistItems("p1")
	if !plItems[0].(*media.Item).IsPlayed {
		t.Fatal("stale playlist copy was not patched")
	}
	shows, _ := cat.CachedLibraryItems("shows")
	seasons, _ := cat.CachedSeasons("show1")
	if shows[0].(*media.Show).UnwatchedCount != 4 || seasons[0].UnwatchedCount != 4 {
		t.Fatalf("stale playlist caused double-decrement: show=%d season=%d", shows[0].(*media.Show).UnwatchedCount, seasons[0].UnwatchedCount)
	}

	// Unwatching with bogus LibraryID "0" still falls back to known libraries and updates show count.
	if err := cat.SetWatched(context.Background(), ep, false); err != nil {
		t.Fatal(err)
	}
	shows, _ = cat.CachedLibraryItems("shows")
	if shows[0].(*media.Show).UnwatchedCount != 5 {
		t.Fatalf("fallback library scan missed show count: got %d, want 5", shows[0].(*media.Show).UnwatchedCount)
	}
}

func TestSetWatchedRollsUpShowInsideCachedPlaylist(t *testing.T) {
	cat := New(&stubBackend{}, t.TempDir())
	now := time.Now()
	cat.put(keyEpisodes("s1"), cacheEntry{
		Items:     []media.ListItem{&media.Item{ID: "ep1", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1", IsPlayed: false}},
		FetchedAt: now,
	})
	cat.put(keyPlaylists, cacheEntry{
		Items:     []media.ListItem{&media.Playlist{ID: "wl", Title: "Watchlist", BuiltIn: true}},
		FetchedAt: now,
	})
	cat.put(keyPlaylist("wl"), cacheEntry{
		Items:     []media.ListItem{&media.Show{ID: "show1", Title: "Andor", UnwatchedCount: 4}},
		FetchedAt: now,
	})

	ep := media.Item{ID: "ep1", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1"}
	if err := cat.SetWatched(context.Background(), ep, true); err != nil {
		t.Fatal(err)
	}
	plItems, _ := cat.CachedPlaylistItems("wl")
	if got := plItems[0].(*media.Show).UnwatchedCount; got != 3 {
		t.Fatalf("show inside cached playlist UnwatchedCount = %d, want 3", got)
	}
}

func TestWatchPatchPreservesMixedPlaylistSnapshot(t *testing.T) {
	cat := New(&stubBackend{}, "")
	show := &media.Show{ID: "show", UnwatchedCount: 2}
	ep := &media.Item{ID: "ep", ShowID: "show", ParentID: "season", ViewOffset: time.Minute}
	cat.put(keyPlaylist("mixed"), cacheEntry{Items: []media.ListItem{show, ep, ep}})
	before, _ := cat.CachedPlaylistItems("mixed")

	// With no season list, duplicate playlist entries still count as one change.
	if err := cat.SetWatched(t.Context(), *ep, true); err != nil {
		t.Fatal(err)
	}
	after, _ := cat.CachedPlaylistItems("mixed")
	if after[0].(*media.Show).UnwatchedCount != 1 || !after[1].(*media.Item).IsPlayed || !after[2].(*media.Item).IsPlayed {
		t.Fatal("expected both episode copies patched and one parent decrement")
	}
	if before[0] != show || before[1] != ep || before[2] != ep || show.UnwatchedCount != 2 || ep.IsPlayed || ep.ViewOffset != time.Minute {
		t.Fatal("watch update modified a previously returned slice or its contents")
	}
}

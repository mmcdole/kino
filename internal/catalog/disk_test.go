package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// memDisk is an in-memory diskStore used by unit tests to seed or intercept
// persistence without touching the filesystem.
type memDisk struct {
	mu      sync.RWMutex
	entries map[string]cachedEntry
}

func newMemDisk() *memDisk {
	return &memDisk{entries: make(map[string]cachedEntry)}
}

func (m *memDisk) get(key string) (cachedEntry, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.entries[key]
	return e, ok
}

func (m *memDisk) put(key string, e cachedEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[key] = e
	return nil
}

func (m *memDisk) updateMatching(ids []string, fn func(map[string]cachedEntry) map[string]cachedEntry, after func(saved []string, err error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	matched := make(map[string]cachedEntry)
	for key, e := range m.entries {
		if slices.ContainsFunc(e.Items, func(it media.ListItem) bool { return slices.Contains(ids, it.GetID()) }) {
			matched[key] = e
		}
	}
	var saved []string
	for key, e := range fn(matched) {
		m.entries[key] = e
		saved = append(saved, key)
	}
	slices.Sort(saved)
	if after != nil {
		after(saved, nil)
	}
}

func openTestDiskCache(t *testing.T) *diskCache {
	t.Helper()
	d, err := openDiskCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func seedDisk[S diskStore](t *testing.T, s S) S {
	t.Helper()
	entries := map[string][]media.ListItem{
		"movies":   {&media.Item{ID: "movie", Title: "Movie"}},
		"episodes": {&media.Item{ID: "episode", Type: media.TypeEpisode, ShowID: "show", ParentID: "season", ViewOffset: time.Minute}},
		"shows":    {&media.Show{ID: "show", EpisodeCount: 10, UnwatchedCount: 5}},
		"seasons":  {&media.Season{ID: "season", ShowID: "show", EpisodeCount: 10, UnwatchedCount: 5}},
		"playlist": {&media.Item{ID: "episode", Type: media.TypeEpisode, ShowID: "show", ParentID: "season"}},
	}
	for key, items := range entries {
		if err := s.put(key, cachedEntry{Items: items, Version: 100, FetchedAt: time.Now().Add(-time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestDiskWatchPatchIsAtomicAndIdempotent(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		t.Run(fmt.Sprint(persistent), func(t *testing.T) {
			var s diskStore = newMemDisk()
			if persistent {
				s = openTestDiskCache(t)
			}
			seedDisk(t, s)
			original, _ := s.get("episodes")
			watch := func(played bool) ([]string, error) {
				var saved []string
				var err error
				change := media.WatchChange{ItemID: "episode", ShowID: "show", SeasonID: "season", Played: played}
				s.updateMatching(change.IDs(), func(lists map[string]cachedEntry) map[string]cachedEntry {
					return patchEntries(lists, change.Apply)
				}, func(keys []string, patchErr error) {
					saved, err = keys, patchErr
				})
				return saved, err
			}

			var wg sync.WaitGroup
			for range 32 {
				wg.Go(func() {
					if _, err := watch(true); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			for _, key := range []string{"episodes", "playlist"} {
				entry, ok := s.get(key)
				item := entry.Items[0].(*media.Item)
				if !ok || !item.IsPlayed || item.ViewOffset != 0 {
					t.Fatalf("unpatched %s", key)
				}
			}
			entry, _ := s.get("episodes")
			if !entry.FetchedAt.Equal(original.FetchedAt) || entry.Version != 100 {
				t.Fatal("local patch changed server freshness")
			}
			shows, _ := s.get("shows")
			seasons, _ := s.get("seasons")
			if shows.Items[0].(*media.Show).UnwatchedCount != 4 || seasons.Items[0].(*media.Season).UnwatchedCount != 4 {
				t.Fatal("duplicate projections or callers double-counted the mutation")
			}
			saved, err := watch(false)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(saved) != "[episodes playlist seasons shows]" {
				t.Fatalf("saved %v; unrelated entries were rewritten", saved)
			}
			shows, _ = s.get("shows")
			seasons, _ = s.get("seasons")
			if shows.Items[0].(*media.Show).UnwatchedCount != 5 || seasons.Items[0].(*media.Season).UnwatchedCount != 5 {
				t.Fatal("unwatch did not restore parent counts")
			}
		})
	}
}

func TestDiskRoundTripPreservesExpiryAndDetachedEntities(t *testing.T) {
	s := seedDisk(t, openTestDiskCache(t))
	stale := cachedEntry{Items: []media.ListItem{&media.Playlist{ID: "p"}}, FetchedAt: time.Now().Add(-24 * time.Hour), Version: 12}
	if err := s.put("stale", stale); err != nil {
		t.Fatal(err)
	}
	loaded, ok := s.get("stale")
	if !ok || !loaded.FetchedAt.Equal(stale.FetchedAt) {
		t.Fatal("disk cache discarded stale data needed for offline fallback")
	}
	loaded.Items[0].(*media.Playlist).Title = "consumer mutation"
	again, _ := s.get("stale")
	if again.Items[0].GetTitle() != "" {
		t.Fatal("read leaked mutable cache state")
	}
}

func TestDiskFailedWriteDoesNotCorruptExistingEntry(t *testing.T) {
	dir := t.TempDir()
	s, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedDisk(t, s)

	// Make directory read-only so temp-file creation fails.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if err := s.put("movies", cachedEntry{Items: []media.ListItem{&media.Item{ID: "new"}}}); err == nil {
		t.Fatal("write to read-only cache dir succeeded")
	}
	got, ok := s.get("movies")
	if !ok || len(got.Items) != 1 || got.Items[0].GetID() != "movie" {
		t.Fatalf("failed write corrupted existing entry: %+v", got)
	}
}

func TestCacheDirNormalizesTrailingSlash(t *testing.T) {
	if a, b := CacheDir("http://host:8096/", "user1"), CacheDir("http://host:8096", "user1"); a != b {
		t.Fatalf("trailing slash changed cache dir: %q vs %q", a, b)
	}
	if a, b := CacheDir("http://host:32400/", ""), CacheDir("http://host:32400", ""); a != b {
		t.Fatalf("trailing slash changed Plex cache dir: %q vs %q", a, b)
	}
}

func TestMultipleInstancesShareDiskCacheDir(t *testing.T) {
	dir := t.TempDir()
	a, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := openDiskCache(dir)
	if err != nil {
		t.Fatalf("second openDiskCache failed: %v", err)
	}
	if err := a.put("k", cachedEntry{Items: []media.ListItem{&media.Library{ID: "1", Name: "Movies"}}}); err != nil {
		t.Fatal(err)
	}
	got, ok := b.get("k")
	if !ok || len(got.Items) != 1 || got.Items[0].GetTitle() != "Movies" {
		t.Fatalf("second instance could not read entry: %+v", got)
	}
}

func TestNewFallsBackToMemoryOnlyWhenCacheDirUnavailable(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := New(context.Background(), fakeBackend{
		movies: func(context.Context) ([]*media.Item, int, error) {
			return []*media.Item{{ID: "m"}}, 1, nil
		},
	}, filepath.Join(blocker, "subdir"))
	defer svc.Close()

	st, err := svc.Load(context.Background(), Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}, UseCache)
	if err != nil || len(st.Items) != 1 || st.Items[0].GetID() != "m" {
		t.Fatalf("memory-only fallback failed: %+v, %v", st, err)
	}
}

func TestFailedSetWatchedDoesNotPassCountCheckOnRevalidate(t *testing.T) {
	var fetches atomic.Int32
	svc, mem := testCatalog(t, fakeBackend{
		playlistServer: watchBackend{watch: func(context.Context) error { return media.ErrServerOffline }},
		count:          func(context.Context) (int, error) { return 1, nil },
		movies: func(context.Context) ([]*media.Item, int, error) {
			fetches.Add(1)
			return []*media.Item{{ID: "movie", IsPlayed: true}}, 1, nil
		},
	})
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	if err := mem.put(r.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "movie", IsPlayed: false}},
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Load(context.Background(), r, UseCache); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true); !errors.Is(err, media.ErrServerOffline) {
		t.Fatalf("expected offline error, got %v", err)
	}
	// Revalidate must perform a full fetch rather than trusting a matching count.
	st, err := svc.Load(context.Background(), r, Revalidate)
	if err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 1 || !st.Items[0].(*media.Item).IsPlayed {
		t.Fatalf("expired watch state bypassed full fetch: fetches=%d, state=%+v", fetches.Load(), st)
	}
}

func TestColdLoadDoesNotCancelNewerVersionFlight(t *testing.T) {
	mem := newMemDisk()
	v100 := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib", Version: 100}
	v101 := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib", Version: 101}
	if err := mem.put(v100.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "old"}},
		FetchedAt: time.Now(),
		Version:   100,
	}); err != nil {
		t.Fatal(err)
	}

	diskGate := &gatedCache{diskStore: mem, key: v100.Key(), started: make(chan struct{}), release: make(chan struct{})}
	fetchStarted, fetchRelease := make(chan struct{}), make(chan struct{})
	var fetches atomic.Int32
	svc := newCatalog(context.Background(), fakeBackend{
		movies: func(ctx context.Context) ([]*media.Item, int, error) {
			if fetches.Add(1) == 1 {
				close(fetchStarted)
				<-fetchRelease
			}
			return []*media.Item{{ID: "fresh-101"}}, 1, nil
		},
	}, diskGate)
	defer svc.Close()

	// Cold Load with older Version: 100 pauses in disk.get.
	done100 := make(chan State, 1)
	go func() {
		st, _ := svc.Load(context.Background(), v100, UseCache)
		done100 <- st
	}()
	<-diskGate.started

	// Newer Load with Version: 101 starts a fetch.
	done101 := make(chan State, 1)
	go func() {
		st, _ := svc.Load(context.Background(), v101, UseCache)
		done101 <- st
	}()
	<-fetchStarted

	// Unblock cold Load; it must join the Version: 101 flight rather than canceling it.
	close(diskGate.release)
	waitSubscribers(t, svc, v101, 2)
	close(fetchRelease)

	st100, st101 := <-done100, <-done101
	if fetches.Load() != 1 {
		t.Fatalf("older cold Load canceled newer version flight: fetches=%d", fetches.Load())
	}
	if st100.Items[0].GetID() != "fresh-101" || st101.Items[0].GetID() != "fresh-101" {
		t.Fatalf("unexpected results: %+v, %+v", st100, st101)
	}
}

type hookPatchDisk struct {
	diskStore
	onPatch func()
}

func (d *hookPatchDisk) updateMatching(ids []string, fn func(map[string]cachedEntry) map[string]cachedEntry, after func(saved []string, err error)) {
	if d.onPatch != nil {
		d.onPatch()
	}
	d.diskStore.updateMatching(ids, fn, after)
}

func TestReconcileWatchPatchesConcurrentlyWarmedCollection(t *testing.T) {
	mem := newMemDisk()
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	if err := mem.put(r.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "movie"}},
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	var svc *Catalog
	hook := &hookPatchDisk{
		diskStore: mem,
		onPatch: func() {
			// Warm r into memory while reconcileWatch is in the middle of disk.patchWatch.
			if _, err := svc.Load(context.Background(), r, UseCache); err != nil {
				t.Errorf("concurrent Load failed: %v", err)
			}
		},
	}
	svc = newCatalog(context.Background(), watchBackend{watch: func(context.Context) error { return nil }}, hook)
	defer svc.Close()

	if _, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true); err != nil {
		t.Fatal(err)
	}
	if !svc.state(r).Items[0].(*media.Item).IsPlayed {
		t.Fatal("collection warmed during disk patchWatch was not patched in memory")
	}
}

type deletePlaylistBackend struct {
	playlistBackend
}

func (deletePlaylistBackend) DeletePlaylist(context.Context, string) error { return nil }

func TestReconcilePlaylistsFencesColdDiskReadAfterDiskExpiration(t *testing.T) {
	mem := newMemDisk()
	r := Playlists()
	if err := mem.put(r.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Playlist{ID: "p1", Title: "Old"}},
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	gate := &gatedCache{diskStore: mem, key: r.Key(), started: make(chan struct{}), release: make(chan struct{})}
	backend := deletePlaylistBackend{
		playlistBackend: playlistBackend{playlists: []*media.Playlist{{ID: "p2", Title: "Fresh"}}},
	}
	svc := newCatalog(context.Background(), backend, gate)
	defer svc.Close()

	done := make(chan State, 1)
	go func() {
		st, _ := svc.Load(context.Background(), r, UseCache)
		done <- st
	}()
	<-gate.started

	if _, err := svc.DeletePlaylist(context.Background(), "p1"); err != nil {
		t.Fatal(err)
	}
	close(gate.release)

	st := <-done
	if len(st.Items) != 1 || st.Items[0].GetID() != "p2" {
		t.Fatalf("cold Load accepted pre-expiration playlist cache: %+v", st)
	}
}

func TestCheckPlaylistsWithoutPlaylistBackendDoesNotPublishError(t *testing.T) {
	svc, _ := testCatalog(t, withoutPlaylists{})
	_, _, err := svc.CheckPlaylists(context.Background(), "movie")
	if !errors.Is(err, ErrNoPlaylists) {
		t.Fatalf("got %v, want ErrNoPlaylists", err)
	}
	if st := svc.state(Playlists()); st.Err != nil || st.Attempt != 0 {
		t.Fatalf("CheckPlaylists polluted collection state: %+v", st)
	}
}

func TestUpdatesUnblocksOnCloseAndNeverReturnsEmpty(t *testing.T) {
	svc, _ := testCatalog(t, fakeBackend{
		movies: func(context.Context) ([]*media.Item, int, error) {
			return []*media.Item{{ID: "m"}}, 1, nil
		},
	})
	// Rapidly publish updates while draining to exercise signal coalescing.
	r := Collection{Kind: KindLibrary, ID: "a", LibraryID: "a"}
	for range 20 {
		if _, err := svc.Load(context.Background(), r, Refresh); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	states, err := svc.Updates(ctx)
	if err != nil || len(states) == 0 {
		t.Fatalf("Updates = (%d states, %v), want non-empty", len(states), err)
	}

	// Next Updates must block until Close unblocks it (never returning an empty slice).
	done := make(chan struct {
		n   int
		err error
	}, 1)
	go func() {
		st, err := svc.Updates(context.Background())
		done <- struct {
			n   int
			err error
		}{len(st), err}
	}()
	time.Sleep(15 * time.Millisecond)
	svc.Close()
	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) || got.n != 0 {
			t.Fatalf("Updates after Close = (%d states, %v), want (0, context.Canceled)", got.n, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("Updates hung after Close")
	}
}

func TestReconcileWatchExpiresWarmParentWhenEpisodeOnlyOnDisk(t *testing.T) {
	svc, mem := testCatalog(t, watchBackend{watch: func(context.Context) error { return nil }})
	shows := Library(media.Library{ID: "a", Type: media.LibraryShow})
	episodes := Episodes("a", "show", "season")
	now := time.Now()
	_ = mem.put(shows.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Show{ID: "show", EpisodeCount: 10, UnwatchedCount: 5}},
		FetchedAt: now,
	})
	_ = mem.put(episodes.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "ep", Type: media.TypeEpisode, ShowID: "show", ParentID: "season"}},
		FetchedAt: now,
	})
	// Warm only shows in memory; episodes stays disk-only.
	if _, err := svc.Load(context.Background(), shows, UseCache); err != nil {
		t.Fatal(err)
	}
	res, err := svc.SetWatched(context.Background(), media.Item{ID: "ep", ShowID: "show", ParentID: "season"}, "a", true)
	if err != nil {
		t.Fatal(err)
	}
	if !svc.state(shows).Stale || len(res.Revalidate) != 1 || res.Revalidate[0].Key() != shows.Key() {
		t.Fatalf("warm parent was not expired/scheduled when disk-only child flipped: state=%+v res=%+v", svc.state(shows), res)
	}
}

func TestReconcileWatchDoesNotDoubleDecrementParentOnConcurrentLoad(t *testing.T) {
	for range 30 {
		dir := t.TempDir()
		disk, err := openDiskCache(dir)
		if err != nil {
			t.Fatal(err)
		}
		shows := Library(media.Library{ID: "a", Type: media.LibraryShow})
		episodes := Episodes("a", "show", "season")
		now := time.Now()
		_ = disk.put(shows.Key(), cachedEntry{
			Items:     []media.ListItem{&media.Show{ID: "show", EpisodeCount: 10, UnwatchedCount: 5}},
			FetchedAt: now,
		})
		_ = disk.put(episodes.Key(), cachedEntry{
			Items:     []media.ListItem{&media.Item{ID: "ep", Type: media.TypeEpisode, ShowID: "show", ParentID: "season"}},
			FetchedAt: now,
		})
		svc := newCatalog(context.Background(), watchBackend{watch: func(context.Context) error { return nil }}, disk)
		if _, err := svc.Load(context.Background(), episodes, UseCache); err != nil {
			svc.Close()
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = svc.Load(context.Background(), shows, UseCache)
		})
		if _, err := svc.SetWatched(context.Background(), media.Item{ID: "ep", ShowID: "show", ParentID: "season"}, "a", true); err != nil {
			wg.Wait()
			svc.Close()
			t.Fatal(err)
		}
		wg.Wait()
		got := svc.state(shows).Items[0].(*media.Show).UnwatchedCount
		svc.Close()
		if got != 4 {
			t.Fatalf("UnwatchedCount = %d, want 4 (double-decrement or missed update)", got)
		}
	}
}

func TestSupersededRefreshAndCheckPlaylistsStillValidateAgainstServer(t *testing.T) {
	t.Run("CheckPlaylists interrupted by SetWatched still hits server", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		var calls atomic.Int32
		backend := playlistBackend{
			playlistServer: watchBackend{watch: func(context.Context) error { return nil }},
			playlists:      []*media.Playlist{{ID: "p"}},
			items: func(ctx context.Context, _ string) ([]*media.Item, error) {
				if calls.Add(1) == 1 {
					close(started)
					<-ctx.Done()
					return nil, ctx.Err()
				}
				<-release
				return []*media.Item{{ID: "movie", IsPlayed: true}}, nil
			},
		}
		svc, mem := testCatalog(t, backend)
		// Seed fresh playlist items WITHOUT "movie".
		_ = mem.put(PlaylistItems("p").Key(), cachedEntry{
			Items:     []media.ListItem{&media.Item{ID: "other"}},
			FetchedAt: time.Now(),
		})
		_ = mem.put(Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}.Key(), cachedEntry{
			Items:     []media.ListItem{&media.Item{ID: "other"}},
			FetchedAt: time.Now(),
		})

		done := make(chan map[string]bool, 1)
		go func() {
			_, contains, err := svc.CheckPlaylists(context.Background(), "movie")
			if err != nil {
				t.Errorf("CheckPlaylists error: %v", err)
			}
			done <- contains
		}()
		<-started
		if _, err := svc.SetWatched(context.Background(), media.Item{ID: "other"}, "lib", true); err != nil {
			t.Fatal(err)
		}
		close(release)
		contains := <-done
		if !contains["p"] || calls.Load() < 2 {
			t.Fatalf("interrupted CheckPlaylists fell back to stale cache: contains=%v calls=%d", contains, calls.Load())
		}
	})

	t.Run("Refresh superseded by abandoned Refresh still fetches", func(t *testing.T) {
		f1Started, f1Release, f2Started := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var calls atomic.Int32
		svc, mem := testCatalog(t, fakeBackend{
			movies: func(ctx context.Context) ([]*media.Item, int, error) {
				switch calls.Add(1) {
				case 1:
					close(f1Started)
					<-f1Release
					return nil, 0, ctx.Err()
				case 2:
					close(f2Started)
					<-ctx.Done()
					return nil, 0, ctx.Err()
				default:
					return []*media.Item{{ID: "fresh"}}, 1, nil
				}
			},
		})
		r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
		_ = mem.put(r.Key(), cachedEntry{Items: []media.ListItem{&media.Item{ID: "cached"}}, FetchedAt: time.Now()})

		done1 := make(chan State, 1)
		go func() {
			st, err := svc.Load(context.Background(), r, Refresh)
			if err != nil {
				t.Errorf("G1 Load error: %v", err)
			}
			done1 <- st
		}()
		<-f1Started

		ctx2, cancel2 := context.WithCancel(context.Background())
		done2 := make(chan error, 1)
		go func() {
			_, err := svc.Load(ctx2, r, Refresh)
			done2 <- err
		}()
		<-f2Started
		cancel2()
		<-done2
		close(f1Release)

		st1 := <-done1
		if len(st1.Items) != 1 || st1.Items[0].GetID() != "fresh" || !st1.Validated {
			t.Fatalf("G1 Refresh returned unvalidated cache after G2 canceled: %+v", st1)
		}
	})
}

func TestUseCacheOnExpiredWatchStateSupersedesCountCheck(t *testing.T) {
	countStarted := make(chan struct{})
	var fullFetches atomic.Int32
	svc, mem := testCatalog(t, fakeBackend{
		count: func(ctx context.Context) (int, error) {
			close(countStarted)
			<-ctx.Done()
			return 0, ctx.Err()
		},
		movies: func(context.Context) ([]*media.Item, int, error) {
			fullFetches.Add(1)
			return []*media.Item{{ID: "movie", IsPlayed: true}}, 1, nil
		},
	})
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	_ = mem.put(r.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "movie", IsPlayed: false}},
		FetchedAt: time.Now().Add(-maxAge - time.Minute),
	})

	revalDone := make(chan State, 1)
	go func() {
		st, _ := svc.Load(context.Background(), r, Revalidate)
		revalDone <- st
	}()
	<-countStarted

	st, err := svc.Load(context.Background(), r, UseCache)
	if err != nil {
		t.Fatal(err)
	}
	reval := <-revalDone
	if fullFetches.Load() != 1 || !st.Items[0].(*media.Item).IsPlayed || !reval.Items[0].(*media.Item).IsPlayed {
		t.Fatalf("UseCache did not supersede stale count-check: full=%d st=%+v reval=%+v", fullFetches.Load(), st, reval)
	}
}

func TestLoadAndUpdatesReturnConsistentState(t *testing.T) {
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	mode := "ok"
	svc, mem := testCatalog(t, fakeBackend{
		movies: func(context.Context) ([]*media.Item, int, error) {
			switch mode {
			case "offline":
				return nil, 0, media.ErrServerOffline
			case "notfound":
				return nil, 0, media.ErrItemNotFound
			default:
				return []*media.Item{{ID: "m"}}, 1, nil
			}
		},
	})
	// Success: Load and published State match on Attempt/Revision/Validated/Err.
	st, err := svc.Load(context.Background(), r, Refresh)
	if err != nil {
		t.Fatal(err)
	}
	pub := svc.state(r)
	if st.Attempt != pub.Attempt || st.Attempt != 1 || st.Revision != pub.Revision || st.Err != nil {
		t.Fatalf("Load=%+v != published=%+v", st, pub)
	}

	// Failure with cached data: both carry Err, Stale, Attempt, and cached Items.
	mode = "offline"
	st, err = svc.Load(context.Background(), r, Refresh)
	pub = svc.state(r)
	if !errors.Is(err, media.ErrServerOffline) || !errors.Is(st.Err, media.ErrServerOffline) || !st.Stale || !pub.Stale || st.Attempt != pub.Attempt || len(st.Items) != 1 {
		t.Fatalf("failure mismatch: Load=%+v published=%+v err=%v", st, pub, err)
	}

	// ErrItemNotFound with cached data: Load withholds stale cached items.
	_ = mem.put(r.Key(), cachedEntry{Items: []media.ListItem{&media.Item{ID: "m"}}, FetchedAt: time.Now()})
	mode = "notfound"
	st, err = svc.Load(context.Background(), r, Refresh)
	if !errors.Is(err, media.ErrItemNotFound) || st.Known || len(st.Items) != 0 {
		t.Fatalf("ErrItemNotFound leaked cached items: %+v %v", st, err)
	}
}

func TestFailedSetWatchedDoesNotResurrectFreshDiskOnConcurrentColdLoad(t *testing.T) {
	mem := newMemDisk()
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	_ = mem.put(r.Key(), cachedEntry{Items: []media.ListItem{&media.Item{ID: "movie"}}, FetchedAt: time.Now()})
	gate := &gatedCache{diskStore: mem, key: r.Key(), started: make(chan struct{}), release: make(chan struct{})}
	var fetches atomic.Int32
	svc := newCatalog(context.Background(), fakeBackend{
		playlistServer: watchBackend{watch: func(context.Context) error { return media.ErrServerOffline }},
		movies: func(context.Context) ([]*media.Item, int, error) {
			fetches.Add(1)
			return []*media.Item{{ID: "movie", IsPlayed: true}}, 1, nil
		},
	}, gate)
	defer svc.Close()

	done := make(chan State, 1)
	go func() {
		st, _ := svc.Load(context.Background(), r, UseCache)
		done <- st
	}()
	<-gate.started

	if _, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true); !errors.Is(err, media.ErrServerOffline) {
		t.Fatalf("expected offline error, got %v", err)
	}
	close(gate.release)

	st := <-done
	if fetches.Load() != 1 || !st.Items[0].(*media.Item).IsPlayed {
		t.Fatalf("concurrent cold Load resurrected fresh disk after failed SetWatched: fetches=%d st=%+v", fetches.Load(), st)
	}
}

func TestMemoryOnlyModeWorksAcrossReadsAndWrites(t *testing.T) {
	backend := fakeBackend{
		playlistServer: watchBackend{watch: func(context.Context) error { return nil }},
		movies: func(context.Context) ([]*media.Item, int, error) {
			return []*media.Item{{ID: "movie"}}, 1, nil
		},
	}
	svc := New(context.Background(), backend, "")
	defer svc.Close()

	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	if _, ok := svc.Cached(r); ok {
		t.Fatal("expected cache miss on empty memory-only catalog")
	}
	if _, err := svc.Load(context.Background(), r, UseCache); err != nil {
		t.Fatal(err)
	}
	if items, ok := svc.Cached(r); !ok || len(items) != 1 {
		t.Fatalf("Cached = %+v, %v", items, ok)
	}
	if _, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true); err != nil {
		t.Fatal(err)
	}
	if !svc.state(r).Items[0].(*media.Item).IsPlayed {
		t.Fatal("SetWatched did not update memory-only state")
	}
}

func TestRefreshDoesNotAcceptCountCheckAsFullFetch(t *testing.T) {
	mem := newMemDisk()
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	_ = mem.put(r.Key(), cachedEntry{Items: []media.ListItem{&media.Item{ID: "old"}}, FetchedAt: time.Now()})
	gate := &gatedCache{diskStore: mem, key: r.Key(), started: make(chan struct{}), release: make(chan struct{})}
	var fullFetches atomic.Int32
	svc := newCatalog(context.Background(), fakeBackend{
		count: func(context.Context) (int, error) { return 1, nil },
		movies: func(context.Context) ([]*media.Item, int, error) {
			fullFetches.Add(1)
			return []*media.Item{{ID: "fresh"}}, 1, nil
		},
	}, gate)
	defer svc.Close()

	done := make(chan State, 1)
	go func() {
		st, err := svc.Load(context.Background(), r, Refresh)
		if err != nil {
			t.Errorf("Refresh error: %v", err)
		}
		done <- st
	}()
	<-gate.started

	// Concurrent Revalidate completes a count check without doing a full fetch.
	if _, err := svc.Load(context.Background(), r, Revalidate); err != nil {
		t.Fatal(err)
	}
	close(gate.release)

	st := <-done
	if fullFetches.Load() != 1 || st.Items[0].GetID() != "fresh" {
		t.Fatalf("Refresh accepted count-check instead of full fetch: full=%d st=%+v", fullFetches.Load(), st)
	}
}

func TestSatisfiedLoadDoesNotCancelUnrelatedFlightOrStickFetchingTrue(t *testing.T) {
	mem := newMemDisk()
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	_ = mem.put(r.Key(), cachedEntry{Items: []media.ListItem{&media.Item{ID: "old"}}, FetchedAt: time.Now()})
	gate := &gatedCache{diskStore: mem, key: r.Key(), started: make(chan struct{}), release: make(chan struct{})}
	countStarted, countRelease := make(chan struct{}), make(chan struct{})
	var fetches atomic.Int32
	svc := newCatalog(context.Background(), fakeBackend{
		count: func(ctx context.Context) (int, error) {
			close(countStarted)
			select {
			case <-countRelease:
				return 1, nil
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		},
		movies: func(context.Context) ([]*media.Item, int, error) {
			fetches.Add(1)
			return []*media.Item{{ID: "fresh"}}, 1, nil
		},
	}, gate)
	defer svc.Close()

	// Caller 1 pauses in cold disk.get for Refresh.
	done1 := make(chan State, 1)
	go func() {
		st, _ := svc.Load(context.Background(), r, Refresh)
		done1 <- st
	}()
	<-gate.started

	// Caller 2 completes a full Refresh, satisfying Caller 1's Refresh.
	if _, err := svc.Load(context.Background(), r, Refresh); err != nil {
		t.Fatal(err)
	}
	// Caller 3 starts an unrelated Revalidate count-check.
	done3 := make(chan error, 1)
	go func() {
		_, err := svc.Load(context.Background(), r, Revalidate)
		done3 <- err
	}()
	<-countStarted

	// Caller 1 resumes: must not cancel Caller 3 or stick Fetching=true.
	close(gate.release)
	close(countRelease)
	if err := <-done3; err != nil {
		t.Fatalf("Caller 3 failed: %v", err)
	}
	st1 := <-done1
	if st1.Fetching || svc.state(r).Fetching || fetches.Load() != 1 {
		t.Fatalf("Fetching stuck or extra fetch triggered: st1=%+v pub=%+v fetches=%d", st1, svc.state(r), fetches.Load())
	}
}

func TestFailedDiskExpireOnUnrequestedPlaylistStillForcesRefetch(t *testing.T) {
	mem := newMemDisk()
	r := Playlists()
	_ = mem.put(r.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Playlist{ID: "p1", Title: "Old"}},
		FetchedAt: time.Now(),
	})
	backend := deletePlaylistBackend{
		playlistBackend: playlistBackend{playlists: []*media.Playlist{{ID: "p2", Title: "Fresh"}}},
	}
	svc := newCatalog(context.Background(), backend, &failingCache{diskStore: mem, fail: true})
	defer svc.Close()

	// DeletePlaylist runs before Playlists() was ever Loaded, and disk.put fails.
	res, err := svc.DeletePlaylist(context.Background(), "p1")
	if err != nil || res.Warning == nil {
		t.Fatalf("expected disk warning on DeletePlaylist, got res=%+v err=%v", res, err)
	}
	// Subsequent UseCache Load must still hit the server instead of trusting disk.
	st, err := svc.Load(context.Background(), r, UseCache)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Items) != 1 || st.Items[0].GetID() != "p2" {
		t.Fatalf("unrequested playlist trusted stale disk after failed disk expiration: %+v", st)
	}
}

func TestFailedSetWatchedExpiresUnrequestedPersistedCollectionsOnDisk(t *testing.T) {
	disk := openTestDiskCache(t)
	movies := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	_ = disk.put(movies.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "movie", IsPlayed: false}},
		FetchedAt: time.Now(),
	})
	var fetches atomic.Int32
	svc := newCatalog(context.Background(), fakeBackend{
		playlistServer: watchBackend{watch: func(context.Context) error { return media.ErrServerOffline }},
		movies: func(context.Context) ([]*media.Item, int, error) {
			fetches.Add(1)
			return []*media.Item{{ID: "movie", IsPlayed: true}}, 1, nil
		},
	}, disk)
	defer svc.Close()

	// Movies was never Loaded in this session; SetWatched fails with uncertain remote state.
	if _, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true); !errors.Is(err, media.ErrServerOffline) {
		t.Fatalf("expected offline error, got %v", err)
	}
	st, err := svc.Load(context.Background(), movies, UseCache)
	if err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 1 || !st.Items[0].(*media.Item).IsPlayed {
		t.Fatalf("unrequested persisted movie library was not expired on failed SetWatched: fetches=%d st=%+v", fetches.Load(), st)
	}
}

func TestWarmExpiryPublishesStaleBeforeFetching(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	svc, _ := testCatalog(t, fakeBackend{
		movies: func(ctx context.Context) ([]*media.Item, int, error) {
			if calls.Add(1) == 1 {
				return []*media.Item{{ID: "v1"}}, 1, nil
			}
			close(started)
			<-ctx.Done()
			return nil, 0, ctx.Err()
		},
	})
	r1 := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib", Version: 1}
	if _, err := svc.Load(context.Background(), r1, UseCache); err != nil {
		t.Fatal(err)
	}
	// Version bumps to 2; caller starts Load and cancels before completion.
	r2 := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib", Version: 2}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := svc.Load(ctx, r2, UseCache)
		done <- err
	}()
	<-started
	if st := svc.state(r2); !st.Stale || st.Validated {
		t.Fatalf("warm expiry published Stale=%v Validated=%v during fetch, want Stale=true Validated=false", st.Stale, st.Validated)
	}
	cancel()
	<-done
	if st := svc.state(r2); !st.Stale || st.Validated || st.Fetching {
		t.Fatalf("canceled warm-expiry fetch left bad state: %+v", st)
	}
}

func TestSetWatchedClearsFetchingForInterruptedUncachedCollectionOnSharedDisk(t *testing.T) {
	dir := t.TempDir()
	diskA, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	diskB, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	fetchStarted, flightExit := make(chan struct{}), make(chan struct{})
	svc := newCatalog(context.Background(), fakeBackend{
		playlistServer: watchBackend{watch: func(context.Context) error { return nil }},
		movies: func(ctx context.Context) ([]*media.Item, int, error) {
			close(fetchStarted)
			<-flightExit
			return nil, 0, ctx.Err()
		},
	}, diskA)
	defer svc.Close()

	// Instance A starts a Load on an empty cache (Known == false, Fetching == true).
	ctx, cancel := context.WithCancel(context.Background())
	loadDone := make(chan error, 1)
	go func() {
		_, err := svc.Load(ctx, r, UseCache)
		loadDone <- err
	}()
	<-fetchStarted

	// Instance B writes r containing "movie" to the shared cache directory.
	if err := diskB.put(r.Key(), cachedEntry{
		Items:     []media.ListItem{&media.Item{ID: "movie", IsPlayed: false}},
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	// SetWatched cancels Instance A's flight and patches the shared disk file.
	res, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true)
	cancel()
	close(flightExit)
	<-loadDone
	if err != nil {
		t.Fatal(err)
	}
	if svc.state(r).Fetching {
		t.Fatalf("State.Fetching stuck true after SetWatched interrupted uncached flight: %+v", svc.state(r))
	}
	if len(res.Revalidate) != 1 || res.Revalidate[0].Key() != r.Key() {
		t.Fatalf("interrupted uncached collection missing from Revalidate: %+v", res)
	}
}

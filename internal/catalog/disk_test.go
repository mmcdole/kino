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

func (m *memDisk) patchWatch(change media.WatchChange) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var saved []string
	for key, e := range patchEntries(m.entries, change.Apply) {
		m.entries[key] = e
		saved = append(saved, key)
	}
	slices.Sort(saved)
	return saved, nil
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
				return s.patchWatch(media.WatchChange{ItemID: "episode", ShowID: "show", SeasonID: "season", Played: played})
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

	st, err := svc.Load(context.Background(), Collection{Kind: KindMovies, ID: "lib", LibraryID: "lib"}, UseCache)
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
	r := Collection{Kind: KindMovies, ID: "lib", LibraryID: "lib"}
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
	v100 := Collection{Kind: KindMovies, ID: "lib", LibraryID: "lib", Version: 100}
	v101 := Collection{Kind: KindMovies, ID: "lib", LibraryID: "lib", Version: 101}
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

func (d *hookPatchDisk) patchWatch(change media.WatchChange) ([]string, error) {
	if d.onPatch != nil {
		d.onPatch()
	}
	return d.diskStore.patchWatch(change)
}

func TestReconcileWatchPatchesConcurrentlyWarmedCollection(t *testing.T) {
	mem := newMemDisk()
	r := Collection{Kind: KindMovies, ID: "lib", LibraryID: "lib"}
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

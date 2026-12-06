package catalog

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/store"
)

// playlistServer is a backend with playlists, for fakes to embed.
type playlistServer interface {
	Backend
	PlaylistBackend
}

type fakeBackend struct {
	playlistServer
	movies    func(context.Context) ([]*media.Item, int, error)
	libraries func(context.Context) ([]media.Library, error)
	count     func(context.Context) (int, error)
}

func (f fakeBackend) GetMovies(ctx context.Context, _ string, _, _ int) ([]*media.Item, int, error) {
	return f.movies(ctx)
}
func (f fakeBackend) GetLibraries(ctx context.Context) ([]media.Library, error) {
	return f.libraries(ctx)
}
func (f fakeBackend) GetLibraryItemCount(ctx context.Context, _, _ string) (int, error) {
	return f.count(ctx)
}

func testService(t *testing.T, backend Backend) (*Service, *store.Memory) {
	t.Helper()
	cache := store.NewMemory()
	service := NewService(context.Background(), backend, cache)
	t.Cleanup(service.Close)
	return service, cache
}

// state returns the published state of r.
func (s *Service) state(r Resource) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.collections[r.Key()]; c != nil {
		return c.state
	}
	return State{}
}

// waitSubscribers blocks until n callers share r's in-flight fetch.
func waitSubscribers(t *testing.T, s *Service, r Resource, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		c := s.collections[r.Key()]
		ok := c != nil && c.flight != nil && c.flight.subscribers == n
		s.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fetch for %s never had %d subscribers", r.Key(), n)
}

func TestRefreshFencesOlderFetchAndSharesReplacement(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	svc, cache := testService(t, fakeBackend{movies: func(ctx context.Context) ([]*media.Item, int, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return []*media.Item{{ID: "old"}}, 1, nil
		}
		return []*media.Item{{ID: "new"}}, 1, nil
	}})
	r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
	oldDone := make(chan Snapshot, 1)
	go func() { snap, _ := svc.Load(context.Background(), r, Browse); oldDone <- snap }()
	<-started
	fresh, err := svc.Load(context.Background(), r, Refresh)
	close(release)
	old := <-oldDone
	if err != nil {
		t.Fatal(err)
	}
	cached, _ := cache.Load(r.Key())
	if fresh.Items[0].GetID() != "new" || cached.Items[0].GetID() != "new" || old.Items[0].GetID() != "new" {
		t.Fatal("superseded work escaped its commit fence")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected one old fetch and one replacement, got %d", calls.Load())
	}
}

func TestConcurrentBrowseSharesFetch(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	svc, cache := testService(t, fakeBackend{movies: func(ctx context.Context) ([]*media.Item, int, error) {
		calls.Add(1)
		<-release
		return []*media.Item{{ID: "new"}}, 1, nil
	}})
	r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
	cache.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Item{ID: "cached"}}})
	result := make(chan Snapshot, 2)
	for range 2 {
		go func() {
			snap, _ := svc.Load(context.Background(), r, Browse)
			result <- snap
		}()
	}
	waitSubscribers(t, svc, r, 2)
	if st := svc.state(r); !st.Known || !st.Fetching || st.Snapshot.Items[0].GetID() != "cached" {
		t.Fatalf("cached data and shared fetch not published: %+v", st)
	}
	close(release)
	a, b := <-result, <-result
	if calls.Load() != 1 {
		t.Fatalf("duplicate requests: %d", calls.Load())
	}
	if a.Items[0].GetID() != "new" || b.Items[0].GetID() != "new" {
		t.Fatalf("shared fetch returned wrong items: %+v, %+v", a, b)
	}
}

func TestLibraryContentAndWatchStateAgeSeparately(t *testing.T) {
	tests := []struct {
		name      string
		policy    Policy
		age       time.Duration
		version   int64
		wantFetch bool
	}{
		{"background check trusts a day-old list with matching count", Revalidate, time.Hour, 100, false},
		{"opening a library refreshes watch state after five minutes", Browse, MaxAge + time.Second, 100, true},
		{"lists older than a day are downloaded again", Revalidate, ContentMaxAge + time.Second, 100, true},
		{"a new server version forces a download", Revalidate, time.Hour, 101, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var fetches atomic.Int32
			svc, cache := testService(t, fakeBackend{
				count: func(context.Context) (int, error) { return 1, nil },
				movies: func(context.Context) ([]*media.Item, int, error) {
					fetches.Add(1)
					return []*media.Item{{ID: "movie", IsPlayed: true}}, 1, nil
				},
			})
			r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib", Version: test.version}
			fetched := time.Now().Add(-test.age)
			cache.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Item{ID: "movie"}}, Version: 100, FetchedAt: fetched})
			result, err := svc.Load(context.Background(), r, test.policy)
			if err != nil {
				t.Fatal(err)
			}
			if got := fetches.Load() == 1; got != test.wantFetch {
				t.Fatalf("downloaded = %v, want %v", got, test.wantFetch)
			}
			if !test.wantFetch && (!result.Validated || !result.FetchedAt.Equal(fetched)) {
				t.Fatal("count check did not validate, or renewed the list's age")
			}
			if test.wantFetch && !result.Items[0].(*media.Item).IsPlayed {
				t.Fatal("expired user state was accepted as fresh")
			}
		})
	}
}

func TestFailedStartupAndRefreshPreserveCacheAndError(t *testing.T) {
	for _, failure := range []error{media.ErrServerOffline, media.ErrAuthFailed, context.DeadlineExceeded} {
		t.Run(failure.Error(), func(t *testing.T) {
			svc, cache := testService(t, fakeBackend{libraries: func(context.Context) ([]media.Library, error) { return nil, failure }})
			r := Resource{Kind: Libraries}
			cache.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Library{ID: "lib"}}})
			result, err := svc.Load(context.Background(), r, Refresh)
			st := svc.state(r)
			if !errors.Is(err, failure) || !st.Known || !errors.Is(st.Err, failure) || !result.Stale || len(result.Items) != 1 {
				t.Fatalf("fallback lost context: %+v, %v", result, err)
			}
			if data, ok := cache.Load(r.Key()); !ok || len(data.Items) != 1 {
				t.Fatal("failed refresh deleted cache")
			}
		})
	}
}

func TestCountValidationDoesNotExtendFreshness(t *testing.T) {
	var fetches atomic.Int32
	svc, cache := testService(t, fakeBackend{
		count: func(context.Context) (int, error) { return 1, nil },
		movies: func(context.Context) ([]*media.Item, int, error) {
			fetches.Add(1)
			return []*media.Item{{ID: "movie"}}, 1, nil
		},
	})
	r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
	fetched := time.Now().Add(-time.Minute)
	cache.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Item{ID: "movie"}}, FetchedAt: fetched})
	result, err := svc.Load(context.Background(), r, Revalidate)
	if err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 0 || !result.FetchedAt.Equal(fetched) {
		t.Fatal("count check renewed stale user data or refetched full list")
	}
}

func TestLastSubscriberCancellationStopsNetworkWork(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	svc, _ := testService(t, fakeBackend{movies: func(ctx context.Context) ([]*media.Item, int, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, 0, ctx.Err()
	}})
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, err := svc.Load(ctx, Resource{Kind: Movies}, Browse); result <- err }()
	<-started
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("orphaned network request")
	}
}

type failingCache struct {
	Cache
	fail bool
}

func (c *failingCache) Save(key string, entry media.CachedList) error {
	if c.fail {
		return errors.New("disk full")
	}
	return c.Cache.Save(key, entry)
}

func TestFailedPersistenceKeepsInMemoryResultWithoutResurrectingOldDisk(t *testing.T) {
	var calls atomic.Int32
	svc, cache := testService(t, fakeBackend{
		movies: func(context.Context) ([]*media.Item, int, error) {
			calls.Add(1)
			return []*media.Item{{ID: "new"}, {ID: "second"}}, 2, nil
		},
		count: func(context.Context) (int, error) { return 2, nil },
	})
	r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
	cache.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Item{ID: "old"}}, FetchedAt: time.Now()})
	svc.cache = &failingCache{Cache: cache, fail: true}
	result, err := svc.Load(context.Background(), r, Revalidate)
	if err != nil || result.Warning == nil || result.Items[0].GetID() != "new" {
		t.Fatalf("usable network result or persistence warning lost: %+v %v", result, err)
	}
	next, err := svc.Load(context.Background(), r, Browse)
	if err != nil || next.Items[0].GetID() != "new" || calls.Load() != 1 {
		t.Fatalf("in-memory snapshot lost or refetched unexpectedly: %+v calls=%d", next, calls.Load())
	}
}

type countingCache struct {
	Cache
	loads atomic.Int32
}

func (c *countingCache) Load(key string) (media.CachedList, bool) {
	c.loads.Add(1)
	return c.Cache.Load(key)
}

func TestHotBrowseServesFromMemoryWithoutDiskRead(t *testing.T) {
	svc, mem := testService(t, fakeBackend{})
	r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
	_ = mem.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Item{ID: "movie"}}, FetchedAt: time.Now()})
	counted := &countingCache{Cache: mem}
	svc.cache = counted

	for range 3 {
		snap, err := svc.Load(context.Background(), r, Browse)
		if err != nil || len(snap.Items) != 1 || snap.Items[0].GetID() != "movie" {
			t.Fatalf("Load = %+v, %v", snap, err)
		}
	}
	if counted.loads.Load() != 1 {
		t.Fatalf("disk loads = %d, want 1 (cold read only)", counted.loads.Load())
	}
}

func TestLoadReportsNetworkWorkSeparatelyFromPayloadSource(t *testing.T) {
	for _, policy := range []Policy{Browse, Revalidate, Refresh} {
		t.Run(map[Policy]string{Browse: "cache", Revalidate: "count check", Refresh: "full fetch"}[policy], func(t *testing.T) {
			var fullFetches atomic.Int32
			svc, cache := testService(t, fakeBackend{
				count: func(context.Context) (int, error) { return 1, nil },
				movies: func(context.Context) ([]*media.Item, int, error) {
					fullFetches.Add(1)
					return []*media.Item{{ID: "movie"}}, 1, nil
				},
			})
			r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
			if err := cache.Save(r.Key(), media.CachedList{Items: []media.ListItem{&media.Item{ID: "movie"}}, FetchedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			result, err := svc.Load(context.Background(), r, policy)
			if err != nil {
				t.Fatal(err)
			}
			wantNetwork := policy != Browse
			if attempts := svc.state(r).Attempt; result.Validated != wantNetwork || (attempts == 1) != wantNetwork {
				t.Fatalf("policy %v: attempts=%d validated=%v", policy, attempts, result.Validated)
			}
			if wantFull := policy == Refresh; (fullFetches.Load() == 1) != wantFull {
				t.Fatalf("policy %v: fullFetches=%d, wantFull=%v", policy, fullFetches.Load(), wantFull)
			}
		})
	}
}

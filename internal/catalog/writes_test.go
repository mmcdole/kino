package catalog

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

func TestPlaylistFreshnessExpiresWithoutDiscardingOfflineFallback(t *testing.T) {
	svc, mem := testCatalog(t, playlistBackend{items: func(context.Context, string) ([]*media.Item, error) { return nil, media.ErrServerOffline }})
	r := PlaylistItems("p")
	mem.put(r.Key(), cachedEntry{Items: []media.ListItem{&media.Item{ID: "movie"}}, FetchedAt: time.Now().Add(-maxAge - time.Second)})
	result, err := svc.Load(context.Background(), r, UseCache)
	if !errors.Is(err, media.ErrServerOffline) || !result.Stale || len(result.Items) != 1 {
		t.Fatalf("lost offline playlist: %+v %v", result, err)
	}
}

type watchBackend struct {
	playlistServer
	watch func(context.Context) error
}

func (b watchBackend) SetWatched(ctx context.Context, _ string, _ bool) error { return b.watch(ctx) }

func TestCloseWaitsForWriteReconciliation(t *testing.T) {
	started, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	svc, _ := testCatalog(t, watchBackend{watch: func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	}})
	result := make(chan error, 1)
	go func() {
		_, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "", true)
		result <- err
	}()
	<-started
	closed := make(chan struct{})
	go func() { svc.Close(); close(closed) }()
	<-canceled
	select {
	case <-closed:
		t.Fatal("Close returned while write still used the cache")
	default:
	}
	close(release)
	<-closed
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestUncertainWatchWriteRequiresRevalidation(t *testing.T) {
	svc, mem := testCatalog(t, watchBackend{watch: func(context.Context) error { return media.ErrServerOffline }})
	r := Collection{Kind: KindLibrary, ID: "lib", LibraryID: "lib"}
	if err := mem.put(r.Key(), cachedEntry{FetchedAt: time.Now(), Items: []media.ListItem{&media.Item{ID: "movie"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Load(context.Background(), r, UseCache); err != nil {
		t.Fatal(err)
	}
	res, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "lib", true)
	if !errors.Is(err, media.ErrServerOffline) || len(res.Revalidate) != 1 || res.Revalidate[0] != r {
		t.Fatalf("uncertain remote write was not scheduled for reconciliation: %+v %v", res, err)
	}
}

func TestWatchPatchUpdatesInMemoryStateWithoutResurrectingOldDisk(t *testing.T) {
	svc, mem := testCatalog(t, fakeBackend{
		playlistServer: watchBackend{watch: func(context.Context) error { return nil }},
		movies: func(context.Context) ([]*media.Item, int, error) {
			return []*media.Item{{ID: "movie", Title: "Current"}}, 1, nil
		},
	})
	r := Collection{Kind: KindLibrary, ID: "a", LibraryID: "a"}
	if err := mem.put(r.Key(), cachedEntry{FetchedAt: time.Now(), Items: []media.ListItem{&media.Item{ID: "movie", Title: "Outdated"}}}); err != nil {
		t.Fatal(err)
	}
	svc.disk = &failingCache{diskStore: mem, fail: true}
	res, err := svc.Load(context.Background(), r, Refresh)
	if err != nil || res.Warning == nil {
		t.Fatal("expected usable content with a persistence warning")
	}
	writeRes, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "a", true)
	if err != nil {
		t.Fatalf("SetWatched = %+v, %v", writeRes, err)
	}
	got := svc.state(r).Items[0].(*media.Item)
	if got.Title != "Current" || !got.IsPlayed {
		t.Fatalf("expected Current marked played without resurrecting Outdated disk data, got %+v", got)
	}
}

func TestWatchPublishesOnlyCollectionsContainingTheItem(t *testing.T) {
	svc, mem := testCatalog(t, watchBackend{watch: func(context.Context) error { return nil }})
	holds := Collection{Kind: KindLibrary, ID: "a", LibraryID: "a"}
	other := Episodes("a", "show", "season")
	for r, id := range map[Collection]string{holds: "movie", other: "episode"} {
		if err := mem.put(r.Key(), cachedEntry{FetchedAt: time.Now(), Items: []media.ListItem{&media.Item{ID: id}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Load(context.Background(), r, UseCache); err != nil {
			t.Fatal(err)
		}
	}
	before := svc.state(other)
	res, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "a", true)
	if err != nil || len(res.Revalidate) != 0 {
		t.Fatalf("unexpected revalidation: %+v %v", res, err)
	}
	if !svc.state(holds).Items[0].(*media.Item).IsPlayed {
		t.Fatal("published state is not patched")
	}
	if after := svc.state(other); after.Revision != before.Revision || svc.collections[other.Key()].revision != 0 {
		t.Fatal("an unrelated collection was revised")
	}
}

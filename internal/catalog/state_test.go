package catalog

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/media"
)

// latest reads updates until pred holds for r's state or the deadline passes.
func latest(t *testing.T, svc *Catalog, r Collection, pred func(State) bool) State {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var last State
	for {
		states, err := svc.Updates(ctx)
		if err != nil {
			t.Fatalf("no matching state for %s; last %+v", r.Key(), last)
		}
		for _, st := range states {
			if st.Collection.Key() == r.Key() {
				last = st
			}
		}
		if last.Collection.Key() == r.Key() && pred(last) {
			return last
		}
	}
}

func TestSlowConsumerStillSeesFinalState(t *testing.T) {
	r := Collection{Kind: Movies, ID: "a", LibraryID: "a"}
	backend := fakeBackend{}
	backend.movies = func(context.Context) ([]*media.Item, int, error) {
		return []*media.Item{{ID: "m"}}, 1, nil
	}
	svc, _ := testCatalog(t, backend)
	for range 50 {
		if _, err := svc.Load(context.Background(), r, Refresh); err != nil {
			t.Fatal(err)
		}
	}
	st := latest(t, svc, r, func(st State) bool { return !st.Fetching })
	if !st.Known || !st.Snapshot.Validated || len(st.Snapshot.Items) != 1 || st.Snapshot.Revision != 50 {
		t.Fatalf("final state lost: %+v", st)
	}
}

func TestCacheHitDoesNotClearErrorButValidatedResultDoes(t *testing.T) {
	r := Collection{Kind: Movies, ID: "a", LibraryID: "a"}
	fail := true
	backend := fakeBackend{movies: func(context.Context) ([]*media.Item, int, error) {
		if fail {
			return nil, 0, media.ErrServerOffline
		}
		return []*media.Item{{ID: "m"}}, 1, nil
	}}
	svc, mem := testCatalog(t, backend)
	if err := mem.Save(r.Key(), cache.Entry{Items: []media.ListItem{&media.Item{ID: "old"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Load(context.Background(), r, Refresh); !errors.Is(err, media.ErrServerOffline) {
		t.Fatalf("expected offline error, got %v", err)
	}
	st := latest(t, svc, r, func(st State) bool { return !st.Fetching })
	if !st.Known || !errors.Is(st.Err, media.ErrServerOffline) {
		t.Fatalf("failed refresh lost cached data or error: %+v", st)
	}

	fail = false
	if _, err := svc.Load(context.Background(), r, Refresh); err != nil {
		t.Fatal(err)
	}
	st = latest(t, svc, r, func(st State) bool { return !st.Fetching && st.Snapshot.Validated })
	if st.Err != nil || st.Snapshot.Items[0].GetID() != "m" {
		t.Fatalf("validated result did not replace the error: %+v", st)
	}
}

func TestWatchPublishesPatchedSnapshot(t *testing.T) {
	svc, mem := testCatalog(t, watchBackend{watch: func(context.Context) error { return nil }})
	r := Collection{Kind: Movies, ID: "a", LibraryID: "a"}
	if err := mem.Save(r.Key(), cache.Entry{FetchedAt: time.Now(), Items: []media.ListItem{&media.Item{ID: "movie"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Load(context.Background(), r, Browse); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Mutate(context.Background(), Mutation{Kind: MutationWatch, ItemID: "movie", LibraryID: "a", Played: true}); err != nil {
		t.Fatal(err)
	}
	latest(t, svc, r, func(st State) bool { return st.Snapshot.Items[0].(*media.Item).IsPlayed })
}

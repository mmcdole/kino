package tui

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// Embed the unused backend contract; unexpected calls fail the test immediately.
type browsingBackend struct {
	catalog.Backend
	gate       chan struct{}
	mu         sync.Mutex
	played     bool
	offline    bool
	movies     []*media.Item
	shows      []*media.Show
	seasons    []*media.Season
	episodes   []*media.Item
	movieCalls atomic.Int32
}

func (b *browsingBackend) LibraryItems(ctx context.Context, _ string, libType media.LibraryType, _, _ int) ([]media.ListItem, int, error) {
	if libType == media.LibraryShow {
		return media.ListItems(b.shows), len(b.shows), nil
	}
	b.movieCalls.Add(1)
	if b.gate != nil {
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-b.gate:
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.offline {
		return nil, 0, media.ErrServerOffline
	}
	if b.movies != nil {
		return media.ListItems(b.movies), len(b.movies), nil
	}
	return []media.ListItem{&media.Item{ID: "movie", Title: "Fresh title", IsPlayed: b.played}}, 1, nil
}
func (b *browsingBackend) Seasons(context.Context, string) ([]*media.Season, error) {
	return b.seasons, nil
}
func (b *browsingBackend) Episodes(context.Context, string) ([]*media.Item, error) {
	return b.episodes, nil
}
func (b *browsingBackend) LibraryItemCount(context.Context, string, media.LibraryType) (int, error) {
	return 1, nil
}
func (b *browsingBackend) SetWatched(_ context.Context, _ string, played bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.played = played
	return nil
}

// start runs cmd in the background, as Bubble Tea would.
func start(cmd tea.Cmd) <-chan tea.Msg {
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	return done
}

// pumpOnce applies the states the catalog publishes within a short wait.
func pumpOnce(m *Model, svc *catalog.Catalog) (*Model, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	states, err := svc.Updates(ctx)
	if err != nil {
		return m, false
	}
	return publish(m, states...), true
}

// pumpUntil applies published states until cond holds.
func pumpUntil(t *testing.T, m *Model, svc *catalog.Catalog, cond func(*Model) bool) *Model {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond(m) {
		if time.Now().After(deadline) {
			t.Fatal("model never reached the expected state")
		}
		m, _ = pumpOnce(m, svc)
	}
	return m
}

// await applies published states until the command's result arrives, then
// applies its result and any states that follow.
func await(t *testing.T, m *Model, svc *catalog.Catalog, done <-chan tea.Msg) *Model {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		select {
		case msg := <-done:
			m = updateModel(m, msg)
			for more := true; more; {
				m, more = pumpOnce(m, svc)
			}
			return m
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("command did not complete")
		}
		m, _ = pumpOnce(m, svc)
	}
}

func TestCatalogDiskCacheAndTUIRequestLifecycle(t *testing.T) {
	dir := t.TempDir()
	m := testModel(t)
	r := catalog.Library(m.libraries[0])

	// Seed the disk cache from a prior session at Version 1.
	rV1 := r
	rV1.Version = 1
	seed := catalog.New(context.Background(), &browsingBackend{
		movies: []*media.Item{{ID: "movie", Title: "Cached title"}},
	}, dir)
	if _, err := seed.Load(context.Background(), rV1, catalog.Refresh); err != nil {
		t.Fatal(err)
	}
	seed.Close()

	// Next session sees Version 2: disk entry is stale, so it displays
	// immediately while a shared server fetch runs behind backend.gate.
	r.Version = 2
	backend := &browsingBackend{gate: make(chan struct{})}
	svc := catalog.New(context.Background(), backend, dir)
	defer svc.Close()
	m.catalog = svc

	view := start(m.pushColumn(r, "A"))
	col := m.topColumn()
	m = pumpUntil(t, m, svc, func(*Model) bool { return col.hasContent })
	if col.selectedMediaItem().Title != "Cached title" || !col.isRefreshing() {
		t.Fatal("cached snapshot not shown during network load")
	}

	// A second UI subscription joins the same catalog fetch.
	shared := start(m.loadCollection(r, catalog.Revalidate, true))
	close(backend.gate)
	m = await(t, m, svc, view)
	m = await(t, m, svc, shared)
	if col.selectedMediaItem().Title != "Fresh title" || col.isRefreshing() {
		t.Fatal("shared completion did not update open view and stop loading")
	}

	m = await(t, m, svc, start(m.beginSetWatched(media.Item{ID: "movie"}, r.LibraryID, true)))
	peek := catalog.New(context.Background(), backend, dir)
	persisted, ok := peek.Cached(r)
	peek.Close()
	if !ok || !persisted[0].(*media.Item).IsPlayed || !col.selectedMediaItem().IsPlayed {
		t.Fatal("watch change did not reconcile persistence and view")
	}

	backend.mu.Lock()
	backend.offline = true
	backend.mu.Unlock()
	m = await(t, m, svc, start(m.loadCollection(r, catalog.Refresh, false)))
	if !col.selectedMediaItem().IsPlayed || !col.hasLoadFailed() || col.isRefreshing() {
		t.Fatal("offline refresh lost watch change or retry state")
	}
	// Offline fallback must survive reopening the disk cache.
	svc.Close()
	reopened := catalog.New(context.Background(), backend, dir)
	defer reopened.Close()
	saved, ok := reopened.Cached(r)
	if !ok || !saved[0].(*media.Item).IsPlayed {
		t.Fatal("offline fallback did not survive reopening disk cache")
	}
}

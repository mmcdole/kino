package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
	"github.com/mmcdole/kino/internal/store"
)

func TestGlobalSearchTypingUpdatesImmediatelyAndStaysAnchored(t *testing.T) {
	m := updateModel(testModel(t), tea.WindowSizeMsg{Width: 120, Height: 40})
	r := catalog.LibraryResource(m.libraries[0])
	items := make([]media.ListItem, 15)
	for i := range items {
		title := fmt.Sprintf("Movie %02d", i)
		items[i] = &media.Item{ID: title, Title: title, Type: media.TypeMovie}
	}
	st := state(r, 1)
	st.Snapshot.Items = items
	m = publish(m, st)

	m.handleGlobalSearch()
	position := func() int { return strings.Index(ansi.Strip(m.View()), "Global Search") }
	anchor := position()
	assertStable := func() {
		t.Helper()
		if position() != anchor {
			t.Fatal("search modal moved as the query changed")
		}
	}

	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("mov")})
	assertStable()
	if m.globalSearch.ResultCount() != 15 || !strings.Contains(ansi.Strip(m.View()), "Movie 00") {
		t.Fatalf("expected immediate results, got count=%d", m.globalSearch.ResultCount())
	}

	// Background snapshot arrival updates an open search in place.
	updated := state(r, 2)
	updated.Snapshot.Items = []media.ListItem{&media.Item{ID: "mv", Title: "Movie Updated", Type: media.TypeMovie}}
	m = publish(m, updated)
	assertStable()
	if !strings.Contains(ansi.Strip(m.View()), "Movie Updated") {
		t.Fatal("open search did not refresh when library snapshot arrived")
	}

	m = updateModel(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	assertStable()
	if m.globalSearch.ResultCount() != 0 || m.globalSearch.Query() != "" {
		t.Fatal("clearing the query left old results")
	}

	m = updateModel(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay == overlaySearch {
		t.Fatal("Esc did not close search")
	}
}

// A search result in a library whose snapshot is cached and fresh must still
// be selected: the catalog answers from cache without publishing a new state.
func TestSearchNavigationCompletesFromFreshCache(t *testing.T) {
	m := testModel(t)
	cache := store.NewMemory()
	backend := &browsingBackend{gate: make(chan struct{})} // any fetch would block
	svc := catalog.NewService(context.Background(), backend, cache)
	defer svc.Close()
	m.catalog = svc
	r := catalog.LibraryResource(m.libraries[0])
	if err := cache.Save(r.Key(), media.CachedList{
		Items: []media.ListItem{
			&media.Item{ID: "first", Title: "First"},
			&media.Item{ID: "target", Title: "Prince of Darkness"},
		},
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	// Background sync has already published the library's snapshot.
	m = await(t, m, svc, start(m.loadResource(r, catalog.Browse, true)))

	entry := search.Entry{Item: &media.Item{ID: "target", Title: "Prince of Darkness"}, LibraryID: r.LibraryID, Type: media.TypeMovie}
	m = await(t, m, svc, start(m.navigateToSearchResult(entry)))
	if m.pendingSelect != nil {
		t.Fatal("navigation still waiting for a state the catalog never publishes")
	}
	if got := m.columns.Top().SelectedMediaItem(); got == nil || got.ID != "target" {
		t.Fatalf("search result not selected: %+v", got)
	}
}

// A show search result is selected in its library and then opened.
func TestSearchNavigationOpensShow(t *testing.T) {
	m := testModel(t)
	r := catalog.LibraryResource(m.libraries[0])
	entry := search.Entry{Item: &media.Show{ID: "show", Title: "Show"}, LibraryID: r.LibraryID, Type: media.TypeShow}
	m.navigateToSearchResult(entry)

	st := state(r, 1)
	st.Snapshot.Items = []media.ListItem{&media.Show{ID: "other", Title: "Other"}, &media.Show{ID: "show", Title: "Show"}}
	m = publish(m, st)
	if m.pendingSelect != nil {
		t.Fatal("selection still pending after its content arrived")
	}
	seasons, ok := m.resource(m.columns.Top().ContentID())
	if !ok || seasons.Kind != catalog.Seasons || seasons.ShowID != "show" {
		t.Fatalf("show not opened: %+v", seasons)
	}
}

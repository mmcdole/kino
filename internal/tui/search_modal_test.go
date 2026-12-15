package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

func TestGlobalSearchTypingUpdatesImmediatelyAndStaysAnchored(t *testing.T) {
	m := updateModel(testModel(t), tea.WindowSizeMsg{Width: 120, Height: 40})
	lib := m.libraries[0]
	items := make([]media.ListItem, 15)
	for i := range items {
		title := fmt.Sprintf("Movie %02d", i)
		items[i] = &media.Item{ID: title, Title: title, Type: media.TypeMovie}
	}
	st := m.statusFor(lib.ID)
	st.loadID = 1
	m = updateModel(m, libraryLoadedMsg{libID: lib.ID, loadID: 1, items: items})

	m.openSearch()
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
	if len(m.searchModal.results) != 15 || !strings.Contains(ansi.Strip(m.View()), "Movie 00") {
		t.Fatalf("expected immediate results, got count=%d", len(m.searchModal.results))
	}

	// Background load arrival updates an open search in place.
	st.loadID = 2
	m = updateModel(m, libraryLoadedMsg{
		libID:  lib.ID,
		loadID: 2,
		items:  []media.ListItem{&media.Item{ID: "mv", Title: "Movie Updated", Type: media.TypeMovie}},
	})
	assertStable()
	if !strings.Contains(ansi.Strip(m.View()), "Movie Updated") {
		t.Fatal("open search did not refresh when library load arrived")
	}

	m = updateModel(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	assertStable()
	if len(m.searchModal.results) != 0 || m.searchModal.query() != "" {
		t.Fatal("clearing the query left old results")
	}

	m = updateModel(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay == overlaySearch {
		t.Fatal("Esc did not close search")
	}
}

func TestSearchNavigationCompletesFromFreshCache(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{{ID: "a", Name: "Movies", Type: media.LibraryMovie}},
		items: map[string][]media.ListItem{
			"a": {
				&media.Item{ID: "first", Title: "First", Type: media.TypeMovie},
				&media.Item{ID: "target", Title: "Prince of Darkness", Type: media.TypeMovie},
			},
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)

	// Warm the cache via background load.
	runCmd(m, m.loadLibrary(b.libraries[0], normalLoad))

	results := m.searchIndex.Search("Prince", m.libraries)
	if len(results) != 1 {
		t.Fatalf("expected one match, got %d", len(results))
	}
	entry := results[0].Entry
	runCmd(m, m.navigateToSearchResult(entry))

	if b.itemCalls.Load() != 1 {
		t.Fatalf("expected fresh cache hit without a second fetch, got %d calls", b.itemCalls.Load())
	}
	if got := m.topColumn().selectedMediaItem(); got == nil || got.ID != "target" {
		t.Fatalf("search result not selected: %+v", got)
	}

	// A previously returned result must resolve to the latest watch state.
	runCmd(m, m.handleSetWatched(true))
	m.handleBack()
	runCmd(m, m.navigateToSearchResult(entry))
	if got := m.topColumn().selectedMediaItem(); got == nil || got.ID != "target" || !got.IsPlayed {
		t.Fatalf("search reopened stale item: %+v", got)
	}
}

func TestSearchNavigationOpensShow(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{{ID: "a", Name: "Shows", Type: media.LibraryShow}},
		items: map[string][]media.ListItem{
			"a": {&media.Show{ID: "other", Title: "Other"}, &media.Show{ID: "show", Title: "Show"}},
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)
	runCmd(m, m.loadLibrary(b.libraries[0], normalLoad))

	entry := search.Entry{ID: "show", LibraryID: "a", Type: media.TypeShow}
	m.navigateToSearchResult(entry)

	top := m.topColumn()
	if top == nil || top.kind != colSeasons || top.id != "show" {
		t.Fatalf("show not opened: %+v", top)
	}
}

func searchResults(n int) []search.Result {
	results := make([]search.Result, n)
	for i := range results {
		title := fmt.Sprintf("Movie %02d", i)
		results[i] = search.Result{Entry: search.Entry{ID: title, Title: title, LibraryID: "lib"}}
	}
	return results
}

func searchTitlePosition(t *testing.T, view string) (int, int) {
	t.Helper()
	for row, line := range strings.Split(ansi.Strip(view), "\n") {
		if col := strings.Index(line, "Global Search"); col >= 0 {
			return row, lipgloss.Width(line[:col])
		}
	}
	t.Fatal("search title missing")
	return 0, 0
}

func TestSearchModalStaysAnchoredAcrossResultStates(t *testing.T) {
	m := newSearchModal()
	m.reset()
	m.setSize(120, 40)
	row, col := searchTitlePosition(t, lipgloss.Place(120, 40, lipgloss.Center, lipgloss.Center, m.view()))
	for _, count := range []int{1, 10, 15, 0} {
		m.input.SetValue("movie")
		m.setResults(searchResults(count))
		r, c := searchTitlePosition(t, lipgloss.Place(120, 40, lipgloss.Center, lipgloss.Center, m.view()))
		if r != row || c != col {
			t.Errorf("%d results: modal moved from (%d,%d) to (%d,%d)", count, row, col, r, c)
		}
	}
}

func TestSearchFitsTerminalWithLongInput(t *testing.T) {
	for _, size := range [][2]int{{180, 50}, {80, 24}, {40, 16}, {24, 10}} {
		m := newSearchModal()
		m.reset()
		m.setSize(size[0], size[1])
		m.input.SetValue(strings.Repeat("界", 80))
		m.setResults(searchResults(20))
		view := m.view()
		if lipgloss.Width(view) > size[0] || lipgloss.Height(view) > size[1] {
			t.Errorf("terminal %dx%d: rendered %dx%d", size[0], size[1], lipgloss.Width(view), lipgloss.Height(view))
		}
	}
}

func TestSearchScrollingSurvivesResizeAndReindex(t *testing.T) {
	m := newSearchModal()
	m.reset()
	m.setSize(120, 40)
	m.input.SetValue("movie")
	results := searchResults(20)
	m.setResults(results)
	for range 15 {
		m.update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m.setSize(40, 12)
	if !strings.Contains(ansi.Strip(m.view()), "Movie 15") {
		t.Fatal("resize scrolled the selection out of view")
	}
	m.setResults(append(results[10:], results[:10]...))
	if m.selected() == nil || m.selected().ID != "Movie 15" || !strings.Contains(ansi.Strip(m.view()), "Movie 15") {
		t.Fatal("reindex changed the selection or scrolled it out of view")
	}
	m.input.SetValue("different")
	m.setResults(results)
	if m.selected().ID != "Movie 00" {
		t.Fatal("a different query did not select its best match")
	}
}

func TestSearchModalAlignmentHeaderAndPaging(t *testing.T) {
	m := newSearchModal()
	m.reset()
	m.setSize(100, 36)

	emptyView := ansi.Strip(m.view())
	if !strings.Contains(emptyView, "Search across all libraries") {
		t.Fatalf("missing empty state hint:\n%s", emptyView)
	}

	m.input.SetValue("in")
	results := []search.Result{
		{Entry: search.Entry{ID: "m1", Year: 2010, Title: "Inception", Type: media.TypeMovie, LibraryID: "lib"}, MatchedIndexes: []int{0, 1}},
		{Entry: search.Entry{ID: "s1", Year: 2021, Title: "Invincible", Type: media.TypeShow, LibraryID: "lib"}, MatchedIndexes: []int{0, 1}},
	}
	results = append(results, searchResults(20)...)
	m.setResults(results)

	view := ansi.Strip(m.view())
	if !strings.Contains(view, "1 / 22") || !strings.Contains(view, "2010") || !strings.Contains(view, "2021") {
		t.Fatalf("missing counter or years:\n%s", view)
	}
	// Movie and Show titles must start at the exact same column.
	var movCol, showCol int
	for _, line := range strings.Split(view, "\n") {
		if idx := strings.Index(line, "Inception"); idx >= 0 {
			movCol = lipgloss.Width(line[:idx])
		}
		if idx := strings.Index(line, "Invincible"); idx >= 0 {
			showCol = lipgloss.Width(line[:idx])
		}
	}
	if movCol == 0 || movCol != showCol {
		t.Fatalf("movie title col (%d) != show title col (%d):\n%s", movCol, showCol, view)
	}

	// PgDown / PgUp move by page.
	m.update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.cursor == 0 {
		t.Fatal("pgdown did not advance cursor")
	}
	m.update(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.cursor != 0 {
		t.Fatalf("pgup returned cursor to %d, want 0", m.cursor)
	}
}

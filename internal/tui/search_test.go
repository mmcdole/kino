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
	r := catalog.Library(m.libraries[0])
	items := make([]media.ListItem, 15)
	for i := range items {
		title := fmt.Sprintf("Movie %02d", i)
		items[i] = &media.Item{ID: title, Title: title, Type: media.TypeMovie}
	}
	st := state(r, 1)
	st.Items = items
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
	updated.Items = []media.ListItem{&media.Item{ID: "mv", Title: "Movie Updated", Type: media.TypeMovie}}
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
	backend := &browsingBackend{
		movies: []*media.Item{
			{ID: "first", Title: "First"},
			{ID: "target", Title: "Prince of Darkness"},
		},
	}
	svc := catalog.New(context.Background(), backend, "")
	defer svc.Close()
	m.catalog = svc
	r := catalog.Library(m.libraries[0])
	// Background sync has already published the library's fresh state.
	m = await(t, m, svc, start(m.loadCollection(r, catalog.UseCache, true)))

	entry := search.Entry{Item: &media.Item{ID: "target", Title: "Prince of Darkness"}, LibraryID: r.LibraryID, Type: media.TypeMovie}
	m = await(t, m, svc, start(m.navigateToSearchResult(entry)))
	if backend.movieCalls.Load() != 1 {
		t.Fatalf("expected fresh cache hit without a second fetch, got %d calls", backend.movieCalls.Load())
	}
	if m.pendingSelect != nil {
		t.Fatal("navigation still waiting for a state the catalog never publishes")
	}
	if got := m.topColumn().SelectedMediaItem(); got == nil || got.ID != "target" {
		t.Fatalf("search result not selected: %+v", got)
	}
}

// A show search result is selected in its library and then opened.
func TestSearchNavigationOpensShow(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	entry := search.Entry{Item: &media.Show{ID: "show", Title: "Show"}, LibraryID: r.LibraryID, Type: media.TypeShow}
	m.navigateToSearchResult(entry)

	st := state(r, 1)
	st.Items = []media.ListItem{&media.Show{ID: "other", Title: "Other"}, &media.Show{ID: "show", Title: "Show"}}
	m = publish(m, st)
	if m.pendingSelect != nil {
		t.Fatal("selection still pending after its content arrived")
	}
	seasons, ok := m.topCollection()
	if !ok || seasons.Kind != catalog.KindSeasons || seasons.ShowID != "show" {
		t.Fatalf("show not opened: %+v", seasons)
	}
}

func searchResults(n int) []search.Result {
	results := make([]search.Result, n)
	for i := range results {
		title := fmt.Sprintf("Movie %02d", i)
		results[i] = search.Result{Entry: search.Entry{Item: &media.Item{ID: title, Title: title}, Title: title, LibraryID: "lib"}}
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
	m := newGlobalSearch()
	m.Reset()
	m.SetSize(120, 40)
	row, col := searchTitlePosition(t, lipgloss.Place(120, 40, lipgloss.Center, lipgloss.Center, m.View()))
	for _, count := range []int{1, 10, 15, 0} {
		m.input.SetValue("movie")
		m.SetResults(searchResults(count))
		r, c := searchTitlePosition(t, lipgloss.Place(120, 40, lipgloss.Center, lipgloss.Center, m.View()))
		if r != row || c != col {
			t.Errorf("%d results: modal moved from (%d,%d) to (%d,%d)", count, row, col, r, c)
		}
	}
}

func TestSearchFitsTerminalWithLongInput(t *testing.T) {
	for _, size := range [][2]int{{180, 50}, {80, 24}, {40, 16}, {24, 10}} {
		m := newGlobalSearch()
		m.Reset()
		m.SetSize(size[0], size[1])
		m.input.SetValue(strings.Repeat("界", 80))
		m.SetResults(searchResults(20))
		view := m.View()
		if lipgloss.Width(view) > size[0] || lipgloss.Height(view) > size[1] {
			t.Errorf("terminal %dx%d: rendered %dx%d", size[0], size[1], lipgloss.Width(view), lipgloss.Height(view))
		}
	}
}

func TestSearchScrollingSurvivesResizeAndReindex(t *testing.T) {
	m := newGlobalSearch()
	m.Reset()
	m.SetSize(120, 40)
	m.input.SetValue("movie")
	results := searchResults(20)
	m.SetResults(results)
	for range 15 {
		m, _, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m.SetSize(40, 12)
	if !strings.Contains(ansi.Strip(m.View()), "Movie 15") {
		t.Fatal("resize scrolled the selection out of view")
	}
	m.SetResults(append(results[10:], results[:10]...))
	if m.Selected() == nil || m.Selected().Item.GetID() != "Movie 15" || !strings.Contains(ansi.Strip(m.View()), "Movie 15") {
		t.Fatal("reindex changed the selection or scrolled it out of view")
	}
	m.input.SetValue("different")
	m.SetResults(results)
	if m.Selected().Item.GetID() != "Movie 00" {
		t.Fatal("a different query did not select its best match")
	}
}

func TestSearchModalAlignmentHeaderAndPaging(t *testing.T) {
	m := newGlobalSearch()
	m.Reset()
	m.SetSize(100, 36)

	emptyView := ansi.Strip(m.View())
	if !strings.Contains(emptyView, "Type to search across all libraries") {
		t.Fatalf("missing empty state hint:\n%s", emptyView)
	}

	m.input.SetValue("in")
	results := []search.Result{
		{Entry: search.Entry{Item: &media.Item{ID: "m1", Title: "Inception", Year: 2010}, Title: "Inception", Type: media.TypeMovie, LibraryID: "lib"}, MatchedIndexes: []int{0, 1}},
		{Entry: search.Entry{Item: &media.Show{ID: "s1", Title: "Invincible", Year: 2021}, Title: "Invincible", Type: media.TypeShow, LibraryID: "lib"}, MatchedIndexes: []int{0, 1}},
	}
	results = append(results, searchResults(20)...)
	m.SetResults(results)

	view := ansi.Strip(m.View())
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
	m, _, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.cursor == 0 {
		t.Fatal("pgdown did not advance cursor")
	}
	m, _, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.cursor != 0 {
		t.Fatalf("pgup returned cursor to %d, want 0", m.cursor)
	}
}

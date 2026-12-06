package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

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

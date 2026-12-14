package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

func summaryModel(t *testing.T, items ...media.ListItem) (*Model, *[]string) {
	t.Helper()
	var asked []string
	b := &stubBackend{
		libraries: []media.Library{{ID: "a", Name: "A", Type: media.LibraryMovie}},
		onSummary: func(_ context.Context, id string) (string, error) {
			asked = append(asked, id)
			return "Synopsis of " + id, nil
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)
	col := newListColumn("A", columnConfig{})
	col.replaceItems(items)
	m.columns = append(m.columns, col)
	updateModel(m, tea.WindowSizeMsg{Width: 200, Height: 50})
	return m, &asked
}

// fire delivers a scheduled debounce as if its delay had passed, runs the
// request and applies its result.
func fire(m *Model, id string) {
	msg := m.startSummary(summaryDebounceMsg{seq: m.summarySeq, id: id})
	if msg == nil {
		return
	}
	updateModel(m, msg())
}

func TestInspectorFetchesMissingSummary(t *testing.T) {
	movie := &media.Item{ID: "m1", Title: "Movie", Type: media.TypeMovie}
	m, asked := summaryModel(t, movie)
	if m.summaryWanted != "" {
		t.Fatal("asked for a summary with the inspector closed")
	}

	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	updateModel(m, tea.WindowSizeMsg{Width: 200, Height: 50})
	if m.summaryWanted != "m1" {
		t.Fatalf("wanted = %q", m.summaryWanted)
	}
	fire(m, "m1")
	if len(*asked) != 1 || !strings.Contains(m.View(), "Synopsis of m1") {
		t.Fatalf("asked %v; inspector:\n%s", *asked, m.View())
	}
	if movie.Summary != "" {
		t.Fatal("the column's item was changed")
	}

	// Remembered: closing and reopening doesn't ask again.
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	if m.summaryWanted != "" || len(*asked) != 1 {
		t.Fatalf("asked again: %v", *asked)
	}
}

func TestInspectorPrefersListedShowSummary(t *testing.T) {
	show := &media.Show{ID: "s1", Title: "Show"}
	m, _ := summaryModel(t, show)
	updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	fire(m, "s1")
	if !strings.Contains(m.View(), "Synopsis of s1") || show.Summary != "" {
		t.Fatal("expected a fetched synopsis without modifying the show")
	}

	listed := *show
	listed.Summary = "Updated synopsis"
	m.topColumn().replaceItems([]media.ListItem{&listed})
	updateModel(m, struct{}{})
	if view := m.View(); !strings.Contains(view, listed.Summary) || strings.Contains(view, "Synopsis of s1") {
		t.Fatal("a cached synopsis displaced the listing")
	}
}

// Moving on before the delay drops the earlier item's request.
func TestSummarySkipsItemsScrolledPast(t *testing.T) {
	m, asked := summaryModel(t,
		&media.Item{ID: "a", Title: "A", Type: media.TypeMovie},
		&media.Item{ID: "b", Title: "B", Type: media.TypeMovie},
	)
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	stale := summaryDebounceMsg{seq: m.summarySeq, id: "a"}
	m.topColumn().moveTo(1)
	updateModel(m, struct{}{})
	if cmd := m.startSummary(stale); cmd != nil {
		t.Fatal("stale debounce started a request")
	}
	fire(m, "b")
	if strings.Join(*asked, ",") != "b" {
		t.Fatalf("asked %v", *asked)
	}
}

type noSummaryBackend struct{ catalog.Backend }

func TestSummaryNotFetchedWhenListedOrUnsupported(t *testing.T) {
	m, _ := summaryModel(t, &media.Show{ID: "s", Title: "S", Summary: "Already here"})
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	if m.summaryWanted != "" {
		t.Fatal("asked for a summary the listing carried")
	}

	// A backend without SummaryBackend never asks for synopses.
	cat := catalog.New(noSummaryBackend{Backend: &stubBackend{}}, "")
	m2 := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m2.cancel)
	col := newListColumn("A", columnConfig{})
	col.replaceItems([]media.ListItem{&media.Item{ID: "x", Title: "X"}})
	m2.columns = append(m2.columns, col)
	m2 = updateModel(m2, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	if m2.summaryWanted != "" {
		t.Fatal("asked a server whose listings carry summaries")
	}
}

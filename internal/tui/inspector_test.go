package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

func TestScrollingKeepsInspectorWithinWindow(t *testing.T) {
	m, _ := summaryModel(t,
		&media.Show{Title: "Short", UnwatchedCount: 1},
		&media.Show{Title: "Jersey Shore: Family Vacation", Year: 2018, ContentRating: "TV-14", Rating: 7.3, UnwatchedCount: 193},
		&media.Item{Title: "Long summary", Summary: strings.Repeat("界", 120), VideoCodec: "HEVC", AudioCodec: "TrueHD"},
	)
	m.showInspector = true
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 27}, {Width: 64, Height: 10}, {Width: 100, Height: 30}} {
		updateModel(m, size)
		for _, row := range []int{0, 1, 2, 1, 0} {
			m.topColumn().moveTo(row)
			view := m.View()
			if w, h := lipgloss.Size(view); w != size.Width || h != size.Height {
				t.Fatalf("row %d rendered %dx%d, want %dx%d\n%s", row, w, h, size.Width, size.Height, view)
			}
			if row == 1 && size.Width == 80 && !strings.Contains(view, "193") {
				t.Fatal("wrapped episode count is missing")
			}
		}
	}
}

func TestInspectorDistinguishesUnknownZeroAndRefreshing(t *testing.T) {
	var i inspector
	i.libraryStatus = map[string]*libraryStatus{
		"lib": {loadState: loadState{loading: true, showSpinner: true}},
	}
	if strings.Contains(i.renderLibraryStatus("lib"), "Items:") {
		t.Fatal("unknown count rendered as a partial or zero count")
	}

	i.libraryStatus = map[string]*libraryStatus{
		"lib": {known: true, count: 0, loadState: loadState{loading: true, showSpinner: true}},
	}
	view := i.renderLibraryStatus("lib")
	if !strings.Contains(view, "Items: 0") || !strings.Contains(view, "Refreshing...") {
		t.Fatal("zero count and refreshing state not distinguished")
	}

	i.libraryStatus = map[string]*libraryStatus{
		"lib": {known: true, count: 12, stale: true, loadState: loadState{err: errors.New("offline")}},
	}
	view = i.renderLibraryStatus("lib")
	if !strings.Contains(view, "Items: 12 (cached)") || !strings.Contains(view, "r to retry") {
		t.Fatal("offline fallback or recovery hint missing")
	}
}

func TestInspectorMixedLibraryTypeAndStyledTruncation(t *testing.T) {
	_, inactive := panelStyles(false)
	var i inspector
	i.setSize(30, 12)
	library := &media.Library{ID: "mix", Name: "Home Videos", Type: media.LibraryMixed}
	if view := ansi.Strip(i.view(library, inactive)); !strings.Contains(view, "Type: Mixed") {
		t.Fatalf("expected Type: Mixed in inspector, got:\n%s", view)
	}

	i.setSize(30, 10)
	movie := &media.Item{
		ID:      "m1",
		Title:   "Long Summary",
		Summary: strings.Repeat("word ", 60),
	}
	stripped := ansi.Strip(i.view(movie, inactive))
	if strings.Contains(stripped, "...…") {
		t.Fatalf("double ellipsis in truncated inspector body:\n%s", stripped)
	}
	if !strings.Contains(stripped, "…") {
		t.Fatalf("missing truncation ellipsis in inspector body:\n%s", stripped)
	}
}

func TestInspectorSmartAndBuiltInPlaylists(t *testing.T) {
	_, inactive := panelStyles(false)
	var i inspector
	i.setSize(34, 14)

	watchlist := &media.Playlist{ID: "wl", Title: "Watchlist", BuiltIn: true, ItemCount: 3}
	wlView := ansi.Strip(i.view(watchlist, inactive))
	if !strings.Contains(wlView, "Type: Built-in List") || strings.Contains(wlView, "x: Delete Playlist") {
		t.Fatalf("unexpected built-in inspector:\n%s", wlView)
	}

	smart := &media.Playlist{ID: "s1", Title: "Unwatched 80s", Smart: true, ItemCount: 14}
	smartView := ansi.Strip(i.view(smart, inactive))
	if !strings.Contains(smartView, "Type: Smart List") || !strings.Contains(smartView, "x: Delete Playlist") {
		t.Fatalf("unexpected smart list inspector:\n%s", smartView)
	}
}

func TestInspectorTitleWrapsAtTwoLines(t *testing.T) {
	if got := ansi.Strip(inspectorTitle("Jersey Shore: Family Vacation", 18)); got != "Jersey Shore:\nFamily Vacation" {
		t.Fatalf("wrapped title = %q", got)
	}
	if got := ansi.Strip(inspectorTitle(strings.Repeat("界", 36), 18)); strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long title = %q", got)
	}
}

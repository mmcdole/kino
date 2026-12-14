package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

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
	var i inspector
	i.setSize(30, 12)
	library := &media.Library{ID: "mix", Name: "Home Videos", Type: media.LibraryMixed}
	if view := ansi.Strip(i.view(library)); !strings.Contains(view, "Type: Mixed") {
		t.Fatalf("expected Type: Mixed in inspector, got:\n%s", view)
	}

	i.setSize(30, 10)
	movie := &media.Item{
		ID:      "m1",
		Title:   "Long Summary",
		Summary: strings.Repeat("word ", 60),
	}
	stripped := ansi.Strip(i.view(movie))
	if strings.Contains(stripped, "...…") {
		t.Fatalf("double ellipsis in truncated inspector body:\n%s", stripped)
	}
	if !strings.Contains(stripped, "…") {
		t.Fatalf("missing truncation ellipsis in inspector body:\n%s", stripped)
	}
}

func TestInspectorSmartAndBuiltInPlaylists(t *testing.T) {
	var i inspector
	i.setSize(34, 14)

	watchlist := &media.Playlist{ID: "wl", Title: "Watchlist", BuiltIn: true, ItemCount: 3}
	wlView := ansi.Strip(i.view(watchlist))
	if !strings.Contains(wlView, "Type: Built-in List") || strings.Contains(wlView, "x: Delete Playlist") {
		t.Fatalf("unexpected built-in inspector:\n%s", wlView)
	}

	smart := &media.Playlist{ID: "s1", Title: "Unwatched 80s", Smart: true, ItemCount: 14}
	smartView := ansi.Strip(i.view(smart))
	if !strings.Contains(smartView, "Type: Smart List") || !strings.Contains(smartView, "x: Delete Playlist") {
		t.Fatalf("unexpected smart list inspector:\n%s", smartView)
	}
}

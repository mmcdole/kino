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
	i.item = &media.Library{ID: "mix", Name: "Home Videos", Type: media.LibraryMixed}
	if view := ansi.Strip(i.view()); !strings.Contains(view, "Type: Mixed") {
		t.Fatalf("expected Type: Mixed in inspector, got:\n%s", view)
	}

	i.setSize(30, 10)
	i.item = &media.Item{
		ID:      "m1",
		Title:   "Long Summary",
		Summary: strings.Repeat("word ", 60),
	}
	stripped := ansi.Strip(i.view())
	if strings.Contains(stripped, "...…") {
		t.Fatalf("double ellipsis in truncated inspector body:\n%s", stripped)
	}
	if !strings.Contains(stripped, "…") {
		t.Fatalf("missing truncation ellipsis in inspector body:\n%s", stripped)
	}
}

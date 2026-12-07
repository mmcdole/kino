package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

func TestInspectorDistinguishesUnknownZeroAndProgress(t *testing.T) {
	var i inspector
	i.libraryStates = map[string]collectionFeedback{"lib": {Activity: loadActivity{Visible: true, Loaded: 3, Total: 20}}}
	if strings.Contains(i.renderLibraryFeedback("lib"), "Items:") {
		t.Fatal("unknown count rendered as a partial or zero count")
	}
	i.libraryStates = map[string]collectionFeedback{"lib": {
		Summary:  collectionSummary{Known: true, Count: 0},
		Activity: loadActivity{Visible: true, Loaded: 3, Total: 20},
	}}
	view := i.renderLibraryFeedback("lib")
	if !strings.Contains(view, "Items: 0") || !strings.Contains(view, "Loading: 3/20") {
		t.Fatal("zero and progress not distinguished")
	}
	i.libraryStates = map[string]collectionFeedback{"lib": {
		Summary: collectionSummary{Known: true, Count: 12, Stale: true}, Error: errors.New("offline"),
	}}
	view = i.renderLibraryFeedback("lib")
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

package search

import (
	"testing"

	"github.com/mmcdole/kino/internal/media"
)

func TestIndexReplaceAndFilterLibraries(t *testing.T) {
	index := NewIndex()
	index.ReplaceLibrary("lib", []media.ListItem{&media.Show{ID: "show", Title: "Old"}})
	index.ReplaceLibrary("lib", []media.ListItem{&media.Show{ID: "show", Title: "Current", Year: 2023}})

	libs := []media.Library{{ID: "lib"}}
	found := index.Search("Current", libs)
	if len(found) != 1 || found[0].Type != media.TypeShow || found[0].Title != "Current" || found[0].ID != "show" || found[0].Year != 2023 {
		t.Fatalf("expected updated show in index, got %+v", found)
	}
	if old := index.Search("Old", libs); len(old) != 0 {
		t.Fatalf("replaced title remained searchable: %+v", old)
	}
	if removed := index.Search("Current", nil); len(removed) != 0 {
		t.Fatal("removed library remained searchable")
	}
}

func TestLocalAndGlobalRanking(t *testing.T) {
	// Exact matches beat prefixes. Equal scores prefer fewer runes, then
	// input order, even when a shorter title uses more bytes.
	titles := []string{"Go abc", "Go 東京", "Go ab", "Go", "Gopher"}
	items := make([]media.ListItem, len(titles))
	for i, title := range titles {
		items[i] = &media.Item{ID: title, Title: title}
	}
	index := NewIndex()
	index.ReplaceLibrary("b", items[2:])
	index.ReplaceLibrary("a", items[:2])
	local := MatchTitles("go", titles)
	global := index.Search("go", []media.Library{{ID: "a"}, {ID: "b"}})
	want := []string{"Go", "Go 東京", "Go ab", "Go abc", "Gopher"}
	if len(local) != len(want) || len(global) != len(want) {
		t.Fatalf("got %d local and %d global matches, want %d", len(local), len(global), len(want))
	}
	for i, title := range want {
		if got := titles[local[i].Index]; got != title || global[i].Title != title {
			t.Errorf("rank %d: local %q, global %q, want %q", i, got, global[i].Title, title)
		}
	}
}

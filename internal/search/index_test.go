package search

import (
	"testing"

	"github.com/mmcdole/kino/internal/media"
)

func TestIndexReplaceAndFilterLibraries(t *testing.T) {
	index := NewIndex()
	index.ReplaceLibrary("lib", []media.ListItem{&media.Show{ID: "show", Title: "Old"}})
	index.ReplaceLibrary("lib", []media.ListItem{&media.Show{ID: "show", Title: "Current"}})

	libs := []media.Library{{ID: "lib"}}
	found := index.Search("Current", libs)
	if len(found) != 1 || found[0].Type != media.TypeShow || found[0].Item.GetTitle() != "Current" {
		t.Fatalf("expected updated show in index, got %+v", found)
	}
	if old := index.Search("Old", libs); len(old) != 0 {
		t.Fatalf("replaced title remained searchable: %+v", old)
	}
	if removed := index.Search("Current", nil); len(removed) != 0 {
		t.Fatal("removed library remained searchable")
	}
}

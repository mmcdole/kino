package tui

import (
	"slices"
	"testing"

	"github.com/mmcdole/kino/internal/media"
)

func ids(v *listView) []string {
	var out []string
	for pos := range v.len() {
		out = append(out, v.at(pos).GetID())
	}
	return out
}

func TestListViewSortAndFilter(t *testing.T) {
	items := []media.ListItem{
		&media.Item{ID: "b", Title: "Bravo", Year: 2001, Rating: 7},
		&media.Item{ID: "a", Title: "Alpha", Year: 1999, Rating: 9},
		&media.Item{ID: "c", Title: "Charlie", Year: 2010, Rating: 5},
	}
	tests := []struct {
		name  string
		field sortField
		dir   sortDirection
		query string
		want  []string
	}{
		{"natural order", sortDefault, sortAsc, "", []string{"b", "a", "c"}},
		{"title ascending", sortTitle, sortAsc, "", []string{"a", "b", "c"}},
		{"title descending", sortTitle, sortDesc, "", []string{"c", "b", "a"}},
		{"release year", sortReleased, sortDesc, "", []string{"c", "b", "a"}},
		{"rating", sortRating, sortDesc, "", []string{"a", "b", "c"}},
		{"filter ranks the best match first", sortTitle, sortDesc, "alp", []string{"a"}},
		{"filter with no matches", sortTitle, sortAsc, "zzz", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			v := &listView{sortField: test.field, sortDir: test.dir, query: test.query}
			v.setItems(items)
			if got := ids(v); !slices.Equal(got, test.want) {
				t.Fatalf("order = %v, want %v", got, test.want)
			}
			if test.want == nil && v.selected() != nil {
				t.Fatal("an empty filter result has a selection")
			}
		})
	}
}

func TestListViewEpisodeOrder(t *testing.T) {
	v := &listView{sortField: sortEpisodeNum}
	v.setItems([]media.ListItem{
		&media.Item{ID: "s2e1", SeasonNum: 2, EpisodeNum: 1},
		&media.Item{ID: "s1e2", SeasonNum: 1, EpisodeNum: 2},
		&media.Item{ID: "s1e1", SeasonNum: 1, EpisodeNum: 1},
	})
	if got := ids(v); !slices.Equal(got, []string{"s1e1", "s1e2", "s2e1"}) {
		t.Fatalf("order = %v", got)
	}
}

func TestListViewKeepsSelectionAcrossReplacement(t *testing.T) {
	v := &listView{sortField: sortTitle, rows: 2}
	v.setItems(testMovies("Alpha", "Bravo", "Charlie"))
	v.selectID("id-Charlie")
	if v.offset != 1 {
		t.Fatalf("cursor off screen: offset %d", v.offset)
	}
	v.setItems(testMovies("Anchor", "Alpha", "Bravo", "Charlie"))
	if v.selected().GetID() != "id-Charlie" {
		t.Fatal("selection moved when an item was added before it")
	}
	v.setItems(testMovies("Alpha"))
	if v.selected().GetID() != "id-Alpha" || v.offset != 0 {
		t.Fatal("cursor not clamped when the selected item disappeared")
	}
}

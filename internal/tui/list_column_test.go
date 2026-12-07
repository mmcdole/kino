package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/mmcdole/kino/internal/media"
)

func TestLibraryCountVisibilityIsIndependentOfActivity(t *testing.T) {
	for _, show := range []bool{false, true} {
		for _, count := range []int{0, 12} {
			for _, active := range []bool{false, true} {
				c := newListColumn("Libraries", columnConfig{})
				c.showLibraryCounts = show
				c.replaceItems([]media.ListItem{&media.Library{ID: "lib", Name: "Movies"}})
				c.setSize(40, 20)
				c.libraryStates = map[string]collectionFeedback{"lib": {
					Summary:  collectionSummary{Known: true, Count: count},
					Activity: loadActivity{Visible: active, Loaded: 3, Total: 20},
				}}
				view := c.view(true)
				if strings.Contains(view, "Movies (") != show || strings.Contains(view, "3/20") || strings.Contains(view, "✓") {
					t.Fatalf("count visibility depends on activity: show=%v active=%v count=%d: %s", show, active, count, view)
				}
			}
		}
	}
}

func TestColumnIndicatorDoesNotMoveTitleOrHideContent(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha"))
	c.feedback = collectionFeedback{Pending: true}
	before := strings.Split(c.renderContent(), "\n")[0]
	c.feedback = collectionFeedback{Pending: true, Activity: loadActivity{Visible: true}}
	during := strings.Split(c.renderContent(), "\n")[0]
	beforePrefix := before[:strings.Index(before, "Movies")]
	duringPrefix := during[:strings.Index(during, "Movies")]
	if lipgloss.Width(beforePrefix) != lipgloss.Width(duringPrefix) {
		t.Fatal("loading indicator moved the title")
	}
	if !strings.Contains(c.view(true), "Alpha") {
		t.Fatal("refresh hides cached items")
	}
}

func TestFailedRefreshKeepsKnownEmptyCollectionAndRetry(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(nil)
	c.feedback = collectionFeedback{Error: errors.New("offline")}
	view := c.view(true)
	if !strings.Contains(view, "No items") || !strings.Contains(view, "Refresh failed") || !strings.Contains(view, "r to retry") {
		t.Fatal("known empty collection lost its meaning after failed refresh")
	}
}

func testMovies(titles ...string) []media.ListItem {
	items := make([]media.ListItem, len(titles))
	for i, t := range titles {
		items[i] = &media.Item{ID: "id-" + t, Title: t, Type: media.TypeMovie}
	}
	return items
}

func selectedID(t *testing.T, c *listColumn) string {
	t.Helper()
	item := c.selectedMediaItem()
	if item == nil {
		t.Fatal("no selected media item")
	}
	return item.ID
}

// replaceItems must keep the cursor on the same item when content is swapped
// (background refresh), even when new items shift its position.
func TestReplaceItemsPreservesCursorByID(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha", "Bravo", "Charlie"))

	c.list.moveTo(1) // Bravo
	if got := selectedID(t, c); got != "id-Bravo" {
		t.Fatalf("setup: selected %q", got)
	}

	// Refresh adds a new item that sorts before Bravo.
	c.replaceItems(testMovies("Alpha", "Anchor", "Bravo", "Charlie"))

	if got := selectedID(t, c); got != "id-Bravo" {
		t.Fatalf("cursor moved off Bravo after refresh: selected %q", got)
	}
	if c.isRefreshing() {
		t.Fatal("refreshing flag not cleared")
	}
}

// When the selected item disappears, the cursor falls back to a clamped index
// rather than jumping to the top.
func TestReplaceItemsFallbackClampedIndex(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha", "Bravo", "Charlie"))
	c.list.moveTo(2) // Charlie

	c.replaceItems(testMovies("Alpha", "Bravo"))

	if idx := c.list.cursor; idx != 1 {
		t.Fatalf("expected clamped cursor 1, got %d", idx)
	}
}

// Sort survives a refresh swap.
func TestReplaceItemsPreservesSort(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha", "Bravo"))
	c.applySort(sortTitle, sortDesc)

	c.replaceItems(testMovies("Alpha", "Bravo", "Charlie"))

	if c.list.sortField != sortTitle || c.list.sortDir != sortDesc {
		t.Fatalf("sort state lost: field=%v dir=%v", c.list.sortField, c.list.sortDir)
	}
	// Descending: Charlie should be first.
	c.list.moveTo(0)
	if got := selectedID(t, c); got != "id-Charlie" {
		t.Fatalf("descending sort not applied to new items: first is %q", got)
	}
}

// An empty column (fresh drill-in) initializes with default sort at cursor 0.
func TestReplaceItemsOnEmptyColumn(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.feedback = collectionFeedback{Pending: true}

	c.replaceItems(testMovies("Alpha", "Bravo"))

	if c.isLoading() {
		t.Fatal("loading flag not cleared")
	}
	if c.list.cursor != 0 || c.list.len() != 2 {
		t.Fatalf("expected fresh load semantics, cursor=%d count=%d", c.list.cursor, c.list.len())
	}
}

func TestRowsFollowItemTypeNotColumn(t *testing.T) {
	episode := &media.Item{ID: "e", Title: "Pilot", Type: media.TypeEpisode, ShowTitle: "Show", SeasonNum: 1, EpisodeNum: 1}
	for _, test := range []struct {
		opts columnConfig
		want string
	}{
		{columnConfig{}, "S01E01 Pilot"},
		{columnConfig{ShowParent: true}, "Show - S01E01 Pilot"},
	} {
		c := newListColumn("test", test.opts)
		c.setSize(60, 10)
		c.replaceItems(nil)
		c.replaceItems([]media.ListItem{episode, &media.Show{ID: "s", Title: "Mixed Show", Year: 2020}})
		view := c.view(true)
		if !strings.Contains(view, test.want) || !strings.Contains(view, "Mixed Show (2020)") {
			t.Fatalf("rows ignored item types: %s", view)
		}
	}
}

func TestLoadFailureAndRetryKeepCachedContentVisible(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(50, 20)
	c.feedback = collectionFeedback{Pending: true}
	c.feedback = collectionFeedback{Error: errors.New("offline")}
	if c.isLoading() || !strings.Contains(c.view(true), "press r to retry") {
		t.Fatal("cold failure did not become retryable")
	}
	c.feedback = collectionFeedback{Pending: true}
	if !c.isLoading() || c.hasLoadFailed() {
		t.Fatal("retry retained failure")
	}
	c.replaceItems(testMovies("Alpha"))
	c.feedback = collectionFeedback{Pending: true}
	c.feedback = collectionFeedback{Error: errors.New("offline")}
	if !strings.Contains(c.view(true), "Refresh failed") || !strings.Contains(c.view(true), "Alpha") {
		t.Fatal("refresh failure hid cached content or retry state")
	}
	c.feedback = collectionFeedback{Pending: true}
	if !c.isRefreshing() || c.hasLoadFailed() {
		t.Fatal("refresh retry state inconsistent")
	}
	c.replaceItems(nil)
	c.feedback = collectionFeedback{Pending: true}
	if c.isLoading() || !c.isRefreshing() {
		t.Fatal("empty snapshot treated as no snapshot")
	}
}

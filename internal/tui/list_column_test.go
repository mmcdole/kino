package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
	"github.com/muesli/termenv"
)

func TestLibraryCountVisibilityIsIndependentOfActivity(t *testing.T) {
	focused, _ := panelStyles(false)
	for _, show := range []bool{false, true} {
		for _, count := range []int{0, 12} {
			for _, active := range []bool{false, true} {
				c := newListColumn("Libraries", columnConfig{})
				c.showLibraryCounts = show
				c.replaceItems([]media.ListItem{&media.Library{ID: "lib", Name: "Movies"}})
				c.setSize(40, 20)
				c.libraryStatus = map[string]*libraryStatus{
					"lib": {known: true, count: count, loadState: loadState{loading: active, showSpinner: active}},
				}
				view := ansi.Strip(c.view(focused))
				if strings.Contains(view, "Movies (") != show || strings.Contains(view, "✓") {
					t.Fatalf("count visibility depends on activity: show=%v active=%v count=%d: %s", show, active, count, view)
				}
			}
		}
	}
}

func TestColumnIndicatorDoesNotMoveTitleOrHideContent(t *testing.T) {
	focused, _ := panelStyles(false)
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha"))
	c.load.loading = true
	before := strings.Split(c.renderContent(focused), "\n")[0]
	c.load.showSpinner = true
	during := strings.Split(c.renderContent(focused), "\n")[0]
	beforePrefix := before[:strings.Index(before, "Movies")]
	duringPrefix := during[:strings.Index(during, "Movies")]
	if lipgloss.Width(beforePrefix) != lipgloss.Width(duringPrefix) {
		t.Fatal("loading indicator moved the title")
	}
	if !strings.Contains(c.view(focused), "Alpha") {
		t.Fatal("refresh hides cached items")
	}
}

func TestFailedRefreshKeepsKnownEmptyColumnAndRetry(t *testing.T) {
	focused, _ := panelStyles(false)
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(nil)
	c.load.err = errors.New("offline")
	view := ansi.Strip(c.view(focused))
	if !strings.Contains(view, "No items") || !strings.Contains(view, "Refresh failed") || !strings.Contains(view, "r to retry") {
		t.Fatal("known empty column lost its meaning after failed refresh")
	}
}

func testMovies(titles ...string) []media.ListItem {
	items := make([]media.ListItem, len(titles))
	for i, title := range titles {
		items[i] = &media.Item{ID: "id-" + title, Title: title, Type: media.TypeMovie}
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

func TestReplaceItemsPreservesCursorByID(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha", "Bravo", "Charlie"))

	c.moveTo(1) // Bravo
	if got := selectedID(t, c); got != "id-Bravo" {
		t.Fatalf("setup: selected %q", got)
	}

	c.replaceItems(testMovies("Alpha", "Anchor", "Bravo", "Charlie"))
	if got := selectedID(t, c); got != "id-Bravo" {
		t.Fatalf("cursor moved off Bravo after refresh: selected %q", got)
	}
}

func TestReplaceItemsFallbackClampedIndex(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha", "Bravo", "Charlie"))
	c.moveTo(2)

	c.replaceItems(testMovies("Alpha", "Bravo"))
	if c.cursor != 1 {
		t.Fatalf("expected clamped cursor 1, got %d", c.cursor)
	}
}

func TestFilterUsesSortedRowOrder(t *testing.T) {
	c := newListColumn("Movies", columnConfig{})
	c.replaceItems(testMovies("Go aa", "Other", "Go bb"))
	c.applySort(sortTitle, sortDesc)
	c.setFilter("go")
	if len(c.visible) != 2 || c.visible[0].Index != 2 || c.visible[1].Index != 0 {
		t.Fatalf("visible rows = %v, want [2 0]", c.visible)
	}
}

func TestReplaceItemsPreservesSort(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.replaceItems(testMovies("Alpha", "Bravo"))
	c.applySort(sortTitle, sortDesc)

	c.replaceItems(testMovies("Alpha", "Bravo", "Charlie"))
	if c.sortField != sortTitle || c.sortDir != sortDesc {
		t.Fatalf("sort state lost: field=%v dir=%v", c.sortField, c.sortDir)
	}
	c.moveTo(0)
	if got := selectedID(t, c); got != "id-Charlie" {
		t.Fatalf("descending sort not applied to new items: first is %q", got)
	}
}

func TestReplaceItemsOnEmptyColumn(t *testing.T) {
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(40, 20)
	c.load.loading = true

	c.replaceItems(testMovies("Alpha", "Bravo"))
	c.load.loading = false
	if c.isLoading() || c.cursor != 0 || len(c.visible) != 2 {
		t.Fatalf("expected fresh load semantics, loading=%v cursor=%d count=%d", c.isLoading(), c.cursor, len(c.visible))
	}
}

func TestRowsFollowItemTypeNotColumn(t *testing.T) {
	focused, _ := panelStyles(false)
	episode := &media.Item{ID: "e", Title: "Pilot", Type: media.TypeEpisode, ShowTitle: "Show", SeasonNum: 1, EpisodeNum: 1}
	for _, tc := range []struct {
		opts columnConfig
		want string
	}{
		{columnConfig{}, "S01E01 Pilot"},
		{columnConfig{ShowParent: true}, "Show - S01E01 Pilot"},
	} {
		c := newListColumn("test", tc.opts)
		c.setSize(60, 10)
		c.replaceItems(nil)
		c.replaceItems([]media.ListItem{episode, &media.Show{ID: "s", Title: "Mixed Show", Year: 2020}})
		view := ansi.Strip(c.view(focused))
		if !strings.Contains(view, tc.want) || !strings.Contains(view, "Mixed Show (2020)") {
			t.Fatalf("rows ignored item types: %s", view)
		}
	}
}

func TestLoadFailureAndRetryKeepCachedContentVisible(t *testing.T) {
	focused, _ := panelStyles(false)
	c := newListColumn("Movies", columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle})
	c.setSize(50, 20)
	c.load.loading = true
	c.load.loading, c.load.err = false, errors.New("offline")
	if c.isLoading() || !strings.Contains(c.view(focused), "press r to retry") {
		t.Fatal("cold failure did not become retryable")
	}
	c.load.loading, c.load.err = true, nil
	if !c.isLoading() || c.hasLoadFailed() {
		t.Fatal("retry retained failure")
	}
	c.replaceItems(testMovies("Alpha"))
	c.load.loading, c.load.err = false, errors.New("offline")
	if !strings.Contains(c.view(focused), "Refresh failed") || !strings.Contains(c.view(focused), "Alpha") {
		t.Fatal("refresh failure hid cached content or retry state")
	}
	c.load.loading, c.load.err = true, nil
	if !c.isRefreshing() || c.hasLoadFailed() {
		t.Fatal("refresh retry state inconsistent")
	}
	c.replaceItems(nil)
	c.load.loading, c.load.err = true, nil
	if c.isLoading() || !c.isRefreshing() {
		t.Fatal("empty list treated as no content")
	}
}

func TestWatchIndicatorsAndYearFit(t *testing.T) {
	c := newListColumn("TV", columnConfig{})
	c.showWatchStatus = true
	item := &media.Item{Title: "Pantheon", Year: 2022}
	for _, tc := range []struct {
		played bool
		offset time.Duration
		mark   string
	}{{false, 0, " "}, {false, time.Minute, "▶"}, {true, 0, "✓"}} {
		item.IsPlayed, item.ViewOffset = tc.played, tc.offset
		got := ansi.Strip(c.renderRow(item, nil, normalRow, 16))
		if got != " "+tc.mark+" Pantheon     " {
			t.Fatalf("partial year or misaligned mark: %q", got)
		}
	}
	c.showWatchStatus = false
	if got := ansi.Strip(c.renderRow(item, nil, activeRow, 20)); got != "   Pantheon (2022)  " {
		t.Fatalf("hidden watch indicator or full year: %q", got)
	}
}

func TestHeadingShowsPositionWhenScrolling(t *testing.T) {
	c := newListColumn("TV", columnConfig{})
	c.kind = colLibrary
	c.setSize(32, 7)
	c.replaceItems(testMovies("A", "B", "C", "D", "E"))
	c.moveTo(3)
	active, _ := panelStyles(false)
	view := ansi.Strip(c.renderContent(active))
	if !strings.HasPrefix(view, "   TV") || !strings.Contains(view, "4 / 5") || strings.Contains(view, "more") {
		t.Fatalf("unexpected column:\n%s", view)
	}
}

func TestSearchAndFilterHighlightSameRunes(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	item := &media.Item{Title: "Amélie", Year: 2001}
	c := newListColumn("Films", columnConfig{})
	c.replaceItems([]media.ListItem{&media.Item{Title: "Zulu"}, item})
	c.applySort(sortTitle, sortAsc)
	c.setFilter("lie")
	if len(c.visible) != 1 || c.selectedItem() != item {
		t.Fatal("wrong sorted result")
	}
	row := c.visible[0]
	modal := newSearchModal()
	result := search.Result{Entry: search.Entry{Title: item.Title}, MatchedIndexes: row.MatchedIndexes}
	local := c.renderRow(item, row.MatchedIndexes, activeRow, 30)
	global := modal.renderResult(result, true, 30)
	for _, line := range []string{local, global} {
		buf := cellbuf.NewBuffer(30, 1)
		cellbuf.SetContent(buf, line)
		prefix, _, found := strings.Cut(ansi.Strip(line), item.Title)
		x := lipgloss.Width(prefix)
		if !found || lipgloss.Width(line) != 30 {
			t.Fatal(line)
		}
		first := buf.Cell(x, 0).Style
		for i := range 6 {
			style := buf.Cell(x+i, 0).Style
			if style.Bg != first.Bg || (style.Fg != first.Fg) != (i >= 3) {
				t.Fatalf("wrong style at rune %d in %q", i, line)
			}
		}
	}
	clipped := rowPart{Text: "Amélie", Matches: row.MatchedIndexes}.truncated(5)
	if len(clipped.Matches) != 1 || clipped.Matches[0] != 3 || clipped.Text != "Amél…" {
		t.Fatalf("highlight leaked into ellipsis: %+v", clipped)
	}
	c.clearFilter()
	for _, row := range c.visible {
		if len(row.MatchedIndexes) != 0 {
			t.Fatal("stale highlight")
		}
	}
}

func TestFilterFitsNarrowColumn(t *testing.T) {
	c := newListColumn("Films", columnConfig{})
	c.replaceItems(testMovies("Dune", "Arrival"))
	c.toggleFilter()
	c.filterInput.SetValue(strings.Repeat("界", 50))
	c.setFilter(c.filterInput.Value())
	for _, width := range []int{15, 26, 80} {
		c.setSize(width, 10)
		if got := lipgloss.Width(c.renderFilterBar()); got > width-borderWidth {
			t.Fatalf("filter bar width %d in column %d", got, width)
		}
	}
}

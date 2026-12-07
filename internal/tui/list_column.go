package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// Layout constants for list columns.
const (
	borderWidth          = 2 // left + right border
	borderHeight         = 2 // top + bottom border
	scrollIndicatorLines = 2 // "↑ more" and "↓ more"
)

// columnKind identifies what kind of list a column displays.
type columnKind uint8

const (
	colLibraries columnKind = iota
	colLibrary
	colSeasons
	colEpisodes
	colPlaylists
	colPlaylistItems
)

// columnConfig describes what a column offers. The zero value is a list in the
// server's natural order.
type columnConfig struct {
	SortFields  []sortField // sorts the user can choose; none means natural order only
	DefaultSort sortField
	ShowParent  bool // name each episode's show, for lists that mix shows
}

// listColumn is a scrollable, sortable, filterable column in the Miller browser.
type listColumn struct {
	kind      columnKind
	id        string        // libraryID, showID, seasonID, or playlistID
	library   media.Library // set when kind == colLibrary
	libraryID string        // owning library ID (for colLibrary, colSeasons, colEpisodes)
	showID    string        // owning show ID (for colSeasons, colEpisodes)

	title      string
	opts       columnConfig
	hasContent bool

	// View state: full item slice, sorted/filtered index view, cursor, scroll.
	items     []media.ListItem
	visible   []int
	cursor    int
	offset    int
	rows      int
	sortField sortField
	sortDir   sortDirection
	query     string

	// Load state for this column.
	loading     bool
	showSpinner bool
	loaded      int
	total       int
	err         error
	loadID      uint64
	cancel      context.CancelFunc

	width, height int
	spinnerFrame  int
	libraryStatus map[string]*libraryStatus // root libraries column only

	filterActive bool
	filterInput  textinput.Model

	showWatchStatus   bool
	showLibraryCounts bool
}

func newListColumn(title string, opts columnConfig) *listColumn {
	ti := textinput.New()
	ti.Placeholder = "type to filter..."
	ti.Prompt = "/ "
	ti.PromptStyle = filterPromptStyle
	ti.TextStyle = accentStyle

	return &listColumn{
		opts:        opts,
		title:       title,
		sortField:   opts.DefaultSort,
		filterInput: ti,
	}
}

func (c *listColumn) update(msg tea.Msg) tea.Cmd {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}

	if c.isFilterTyping() {
		switch keyMsg.String() {
		case "esc":
			c.clearFilter()
			return nil
		case "enter":
			c.filterInput.Blur()
			return nil
		case "backspace":
			if c.filterInput.Value() == "" {
				c.clearFilter()
				return nil
			}
		}
		var cmd tea.Cmd
		c.filterInput, cmd = c.filterInput.Update(msg)
		c.setFilter(c.filterInput.Value())
		return cmd
	}

	page := c.rows
	switch keyMsg.String() {
	case "j", "down":
		c.move(1)
	case "k", "up":
		c.move(-1)
	case "g", "home":
		c.moveTo(0)
	case "G", "end":
		c.moveTo(len(c.visible) - 1)
	case "ctrl+d":
		c.move(page / 2)
	case "ctrl+u":
		c.move(-page / 2)
	case "pgdown":
		c.move(page)
	case "pgup":
		c.move(-page)
	}
	return nil
}

func (c *listColumn) view(focused bool) string {
	style := inactiveBorder
	if focused {
		style = activeBorder
	}
	frameW, frameH := style.GetFrameSize()
	return style.
		Width(c.width - frameW).
		Height(c.height - frameH).
		Render(c.renderContent())
}

func (c *listColumn) setSize(width, height int) {
	c.width = width
	c.height = height
	c.resizeRows()
}

func (c *listColumn) selectedItem() media.ListItem {
	if c.cursor < 0 || c.cursor >= len(c.visible) {
		return nil
	}
	return c.items[c.visible[c.cursor]]
}

func (c *listColumn) selectedLibrary() *media.Library {
	lib, _ := c.selectedItem().(*media.Library)
	return lib
}

func (c *listColumn) selectedMediaItem() *media.Item {
	item, _ := c.selectedItem().(*media.Item)
	return item
}

func (c *listColumn) selectedPlaylist() *media.Playlist {
	playlist, _ := c.selectedItem().(*media.Playlist)
	return playlist
}

func (c *listColumn) canDrillInto() bool {
	switch c.selectedItem().(type) {
	case *media.Library, *media.Show, *media.Season, *media.Playlist:
		return true
	default:
		return false
	}
}

func (c *listColumn) beginLoad(loadID uint64, cancel context.CancelFunc) {
	if c.cancel != nil {
		c.cancel()
	}
	c.loading = true
	c.showSpinner = false
	c.loaded = 0
	c.total = 0
	c.err = nil
	c.loadID = loadID
	c.cancel = cancel
}

func (c *listColumn) finishLoad(err error) {
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.loading = false
	c.showSpinner = false
	c.loaded = 0
	c.total = 0
	c.err = err
}

func (c *listColumn) isLoading() bool     { return c.loading && !c.hasContent }
func (c *listColumn) isRefreshing() bool  { return c.loading && c.hasContent }
func (c *listColumn) hasLoadFailed() bool { return !c.loading && c.err != nil }

// replaceItems swaps the column's content while preserving the selected item,
// sort, and filter. On first load it initializes the default sort at the top.
func (c *listColumn) replaceItems(items []media.ListItem) {
	if !c.hasContent {
		c.hasContent = true
		c.clearFilter()
		c.sortField = c.opts.DefaultSort
		c.sortDir = sortAsc
		c.cursor = 0
		c.offset = 0
	}
	selected := c.selectedItem()
	cursor := c.cursor
	c.items = slices.Clone(items)
	c.rebuild()
	if selected == nil || !c.selectByID(selected.GetID()) {
		c.moveTo(cursor)
	}
}

// applySort orders the column and moves the cursor to the top. An active filter
// survives the re-sort.
func (c *listColumn) applySort(field sortField, dir sortDirection) {
	c.sortField, c.sortDir = field, dir
	c.rebuild()
	c.moveTo(0)
}

func (c *listColumn) setFilter(query string) {
	c.query = query
	c.rebuild()
	c.moveTo(0)
}

// hasItem reports whether id exists in the column's items regardless of active filter.
func (c *listColumn) hasItem(id string) bool {
	if id == "" {
		return true
	}
	for _, it := range c.items {
		if it.GetID() == id {
			return true
		}
	}
	return false
}

// selectByID selects the item with id. An empty id always succeeds.
func (c *listColumn) selectByID(id string) bool {
	if id == "" {
		return true
	}
	for pos, idx := range c.visible {
		if c.items[idx].GetID() == id {
			c.moveTo(pos)
			return true
		}
	}
	return false
}

func (c *listColumn) move(delta int) { c.moveTo(c.cursor + delta) }

func (c *listColumn) moveTo(pos int) {
	c.cursor = max(0, min(pos, len(c.visible)-1))
	c.scroll()
}

func (c *listColumn) scroll() {
	if c.rows == 0 {
		return
	}
	c.offset = max(0, min(c.offset, c.cursor, len(c.visible)-c.rows))
	if c.cursor >= c.offset+c.rows {
		c.offset = c.cursor - c.rows + 1
	}
}

func (c *listColumn) rebuild() {
	order := make([]int, len(c.items))
	for i := range order {
		order[i] = i
	}
	if c.sortField != sortDefault {
		slices.SortStableFunc(order, func(a, b int) int {
			res := compareItems(c.sortField, c.items[a], c.items[b])
			if c.sortDir == sortDesc {
				return -res
			}
			return res
		})
	}
	if c.query == "" {
		c.visible = order
		return
	}
	titles := make([]string, len(order))
	for i, idx := range order {
		titles[i] = displayTitle(c.items[idx])
	}
	matches := search.MatchTitles(c.query, titles)
	c.visible = make([]int, len(matches))
	for i, match := range matches {
		c.visible[i] = order[match.Index]
	}
}

func (c *listColumn) toggleFilter() {
	c.filterActive = true
	c.filterInput.Focus()
	c.resizeRows()
}

func (c *listColumn) isFilterTyping() bool { return c.filterActive && c.filterInput.Focused() }

func (c *listColumn) clearFilter() {
	c.filterActive = false
	c.filterInput.SetValue("")
	c.filterInput.Blur()
	c.setFilter("")
	c.resizeRows()
}

func (c *listColumn) resizeRows() {
	rows := c.height - borderHeight - scrollIndicatorLines - 1 // -1 for title
	if c.filterActive {
		rows--
	}
	c.rows = max(1, rows)
	c.scroll()
}

func (c *listColumn) renderContent() string {
	itemWidth := max(c.width-borderWidth, 10)

	title := "  " + c.title
	if c.isRefreshing() && c.showSpinner {
		title = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " " + c.title
	}
	titleLine := accentStyle.Render(truncate(title, itemWidth))

	if c.isLoading() {
		spinner := spinnerFrames[c.spinnerFrame%len(spinnerFrames)]
		loadingLine := " "
		if c.showSpinner {
			if c.total > 0 {
				loadingLine = dimStyle.Render(fmt.Sprintf("%s Loading %d/%d...", spinner, c.loaded, c.total))
			} else {
				loadingLine = dimStyle.Render(spinner + " Loading...")
			}
		}
		return titleLine + "\n" + " " + "\n" + loadingLine + "\n" + " "
	}

	if c.hasLoadFailed() && !c.hasContent {
		failedLine := errorStyle.Render("✗ Failed to load")
		retryLine := dimStyle.Render("press r to retry")
		return titleLine + "\n" + " " + "\n" + failedLine + "\n" + retryLine
	}

	count := len(c.visible)
	if count == 0 {
		emptyMsg := dimStyle.Render("No items")
		if c.filterActive && c.query != "" {
			emptyMsg = dimStyle.Render("No matches")
		}
		header, footer := " ", " "
		if c.hasLoadFailed() {
			header = errorStyle.Render("Refresh failed")
			footer = dimStyle.Render("press r to retry")
		}
		content := titleLine + "\n" + header + "\n" + emptyMsg + "\n" + footer
		if c.filterActive {
			content += "\n" + c.renderFilterBar()
		}
		return content
	}

	end := min(c.offset+c.rows, count)
	lines := make([]string, 0, end-c.offset)
	for pos := c.offset; pos < end; pos++ {
		lines = append(lines, c.renderRow(c.items[c.visible[pos]], pos == c.cursor, itemWidth))
	}

	header := " "
	if c.hasLoadFailed() {
		header = errorStyle.Render(truncate("Refresh failed · r to retry", itemWidth))
	} else if c.offset > 0 {
		header = dimStyle.Render("↑ more")
	}
	footer := " "
	if end < count {
		footer = dimStyle.Render("↓ more")
	}

	content := titleLine + "\n" + header + "\n" + strings.Join(lines, "\n") + "\n" + footer
	if c.filterActive {
		content += "\n" + c.renderFilterBar()
	}
	return content
}

func (c *listColumn) renderFilterBar() string {
	input := c.filterInput.View()
	if c.query == "" {
		return input
	}
	return input + dimStyle.Render(fmt.Sprintf(" [%d/%d]", len(c.visible), len(c.items)))
}

// ----------------------------------------------------------------------------
// Direct item field accessors for sorting and filtering
// ----------------------------------------------------------------------------

func displayTitle(item media.ListItem) string {
	if s, ok := item.(*media.Season); ok {
		return seasonTitle(*s)
	}
	return item.GetTitle()
}

func sortKeyTitle(item media.ListItem) string {
	switch v := item.(type) {
	case *media.Item:
		if v.SortTitle != "" {
			return v.SortTitle
		}
	case *media.Show:
		if v.SortTitle != "" {
			return v.SortTitle
		}
	}
	return displayTitle(item)
}

func itemYear(item media.ListItem) int {
	switch v := item.(type) {
	case *media.Item:
		return v.Year
	case *media.Show:
		return v.Year
	default:
		return 0
	}
}

func itemAddedAt(item media.ListItem) int64 {
	switch v := item.(type) {
	case *media.Item:
		return v.AddedAt
	case *media.Show:
		return v.AddedAt
	default:
		return 0
	}
}

func itemUpdatedAt(item media.ListItem) int64 {
	switch v := item.(type) {
	case *media.Item:
		return v.UpdatedAt
	case *media.Show:
		return v.UpdatedAt
	case *media.Library:
		return v.UpdatedAt
	case *media.Playlist:
		return v.UpdatedAt
	default:
		return 0
	}
}

func itemRating(item media.ListItem) float64 {
	switch v := item.(type) {
	case *media.Item:
		return v.Rating
	case *media.Show:
		return v.Rating
	default:
		return 0
	}
}

func compareItems(field sortField, a, b media.ListItem) int {
	switch field {
	case sortTitle:
		return cmp.Compare(strings.ToLower(sortKeyTitle(a)), strings.ToLower(sortKeyTitle(b)))
	case sortDateAdded:
		return cmp.Compare(itemAddedAt(a), itemAddedAt(b))
	case sortLastUpdated:
		return cmp.Compare(itemUpdatedAt(a), itemUpdatedAt(b))
	case sortReleased:
		return cmp.Compare(itemYear(a), itemYear(b))
	case sortDuration:
		var da, db int64
		if v, ok := a.(*media.Item); ok {
			da = int64(v.Duration)
		} else if v, ok := a.(*media.Playlist); ok {
			da = int64(v.Duration)
		}
		if v, ok := b.(*media.Item); ok {
			db = int64(v.Duration)
		} else if v, ok := b.(*media.Playlist); ok {
			db = int64(v.Duration)
		}
		return cmp.Compare(da, db)
	case sortRating:
		return cmp.Compare(itemRating(a), itemRating(b))
	case sortEpisodeNum:
		ea, okA := a.(*media.Item)
		eb, okB := b.(*media.Item)
		if !okA || !okB {
			return 0
		}
		return cmp.Or(cmp.Compare(ea.SeasonNum, eb.SeasonNum), cmp.Compare(ea.EpisodeNum, eb.EpisodeNum))
	}
	return 0
}

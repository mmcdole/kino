package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// Layout constants for list columns.
const (
	borderWidth  = 2 // left + right border
	borderHeight = 2 // top + bottom border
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
	kind              columnKind
	id                string // library, show, season, or playlist ID
	libraryID         string // owning library for library, season, and episode columns
	title             string
	opts              columnConfig
	showWatchStatus   bool
	showLibraryCounts bool

	load          *loadState                // shared with libraryStatus for libraries and playlists
	libraryStatus map[string]*libraryStatus // root column only
	hasContent    bool

	items        []media.ListItem
	visible      []search.TitleMatch // ranked rows and highlights
	sortField    sortField
	sortDir      sortDirection
	filterActive bool
	filterInput  textinput.Model
	query        string

	cursor        int
	offset        int
	rows          int
	width, height int
	spinnerFrame  int
}

func newListColumn(title string, opts columnConfig) *listColumn {
	ti := textinput.New()
	ti.Placeholder = "type to filter..."
	ti.Prompt = "/ "
	ti.PromptStyle = theme.filterPromptStyle
	ti.TextStyle = theme.accentStyle
	ti.PlaceholderStyle = theme.dimStyle

	return &listColumn{
		opts:        opts,
		title:       title,
		sortField:   opts.DefaultSort,
		load:        &loadState{},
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

func (c *listColumn) view(style panelStyle) string {
	frameW, frameH := style.frame.GetFrameSize()
	return style.frame.
		Width(c.width - frameW).
		Height(c.height - frameH).
		Render(c.renderContent(style))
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
	return c.items[c.visible[c.cursor].Index]
}

func (c *listColumn) selectedLibrary() *media.Library {
	lib, _ := c.selectedItem().(*media.Library)
	return lib
}

func (c *listColumn) selectedMediaItem() *media.Item {
	item, _ := c.selectedItem().(*media.Item)
	return item
}

// selectedListTarget returns the selected movie, episode, or show — the kinds
// of items that can belong to a playlist or list.
func (c *listColumn) selectedListTarget() media.ListItem {
	switch v := c.selectedItem().(type) {
	case *media.Item, *media.Show:
		return v
	default:
		return nil
	}
}

func (c *listColumn) selectedPlaylist() *media.Playlist {
	playlist, _ := c.selectedItem().(*media.Playlist)
	return playlist
}

func (c *listColumn) sharesLoad() bool {
	return c.kind == colLibrary || c.kind == colPlaylists
}

func (c *listColumn) isLoading() bool     { return c.load.loading && !c.hasContent }
func (c *listColumn) isRefreshing() bool  { return c.load.loading && c.hasContent }
func (c *listColumn) hasLoadFailed() bool { return !c.load.loading && c.load.err != nil }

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

// itemByID looks through the full list, including filtered-out items.
func (c *listColumn) itemByID(id string) media.ListItem {
	for _, item := range c.items {
		if item.GetID() == id {
			return item
		}
	}
	return nil
}

// selectByID selects the item with id. An empty id always succeeds.
func (c *listColumn) selectByID(id string) bool {
	if id == "" {
		return true
	}
	for pos, idx := range c.visible {
		if c.items[idx.Index].GetID() == id {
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
	order := make([]search.TitleMatch, len(c.items))
	for i := range order {
		order[i].Index = i
	}
	if c.sortField != sortDefault {
		slices.SortStableFunc(order, func(a, b search.TitleMatch) int {
			res := compareItems(c.sortField, c.items[a.Index], c.items[b.Index])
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
	for i, row := range order {
		titles[i] = c.rowTitle(c.items[row.Index])
	}
	c.visible = search.MatchTitles(c.query, titles)
	for i, match := range c.visible {
		c.visible[i].Index = order[match.Index].Index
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
	rows := c.height - borderHeight - 2 // heading and status line
	if c.filterActive {
		rows--
	}
	c.rows = max(1, rows)
	c.scroll()
}

func (c *listColumn) heading(style panelStyle, width int) string {
	// Align the heading with the first character after the row indicator.
	prefix := "  "
	if c.isRefreshing() && c.load.showSpinner {
		prefix = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " "
	} else if c.load.refreshed() {
		prefix = "✓ "
	}
	if c.kind != colLibraries {
		prefix = " " + prefix
	}
	title := prefix + c.title
	if count := len(c.visible); count > c.rows {
		position := fmt.Sprintf(" %d / %d ", c.cursor+1, count)
		if gap := width - lipgloss.Width(title) - len(position); gap >= 2 {
			return style.heading.Render(title) + strings.Repeat(" ", gap) + theme.dimStyle.Render(position)
		}
	}
	return style.heading.Render(truncate(title, width))
}

func (c *listColumn) renderContent(style panelStyle) string {
	itemWidth := max(c.width-borderWidth, 10)
	titleLine := c.heading(style, itemWidth)

	if c.isLoading() {
		spinner := spinnerFrames[c.spinnerFrame%len(spinnerFrames)]
		loadingLine := " "
		if c.load.showSpinner {
			loadingLine = theme.dimStyle.Render(spinner + " Loading...")
		}
		return titleLine + "\n" + " " + "\n" + loadingLine + "\n" + " "
	}

	if c.hasLoadFailed() && !c.hasContent {
		failedLine := theme.errorStyle.Render("✗ Failed to load")
		retryLine := theme.dimStyle.Render("press r to retry")
		return titleLine + "\n" + " " + "\n" + failedLine + "\n" + retryLine
	}

	count := len(c.visible)
	if count == 0 {
		emptyMsg := theme.dimStyle.Render("No items")
		if c.filterActive && c.query != "" {
			emptyMsg = theme.dimStyle.Render("No matches")
		}
		header, footer := " ", " "
		if c.hasLoadFailed() {
			header = theme.errorStyle.Render("Refresh failed")
			footer = theme.dimStyle.Render("press r to retry")
		}
		content := titleLine + "\n" + header + "\n" + emptyMsg + "\n" + footer
		if c.filterActive {
			content += "\n" + c.renderFilterBar()
		}
		return content
	}

	end := min(c.offset+c.rows, count)
	lines := []string{titleLine, ""}
	if c.hasLoadFailed() {
		lines[1] = theme.errorStyle.Render(truncate("Refresh failed · r to retry", itemWidth))
	}
	for pos := c.offset; pos < end; pos++ {
		state := normalRow
		if pos == c.cursor {
			state = style.selection
		}
		row := c.visible[pos]
		lines = append(lines, c.renderRow(c.items[row.Index], row.MatchedIndexes, state, itemWidth))
	}
	content := strings.Join(lines, "\n")
	if c.filterActive {
		content += "\n" + c.renderFilterBar()
	}
	return content
}

func (c *listColumn) renderFilterBar() string {
	width := max(1, c.width-borderWidth)
	var count string
	if c.query != "" {
		count = fmt.Sprintf(" [%d/%d]", len(c.visible), len(c.items))
		if width-len(count) < 8 {
			count = ""
		}
	}
	field := c.filterInput
	field.Width = max(1, width-len(count)-lipgloss.Width(field.Prompt)-1)
	field.SetCursor(field.Position())
	return ansi.Truncate(field.View(), width-len(count), "") + theme.dimStyle.Render(count)
}

func displayTitle(item media.ListItem) string {
	if s, ok := item.(*media.Season); ok {
		return seasonTitle(*s)
	}
	return item.GetTitle()
}

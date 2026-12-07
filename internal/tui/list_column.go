package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// Layout constants for list columns.
const (
	// Border adds 1 char on each side (left+right for width, top+bottom for height).
	borderWidth  = 2
	borderHeight = 2

	// Scroll indicators ("↑ more" and "↓ more") each take 1 line.
	scrollIndicatorLines = 2
)

// columnConfig describes what a column offers. The zero value is a list in
// the server's natural order.
type columnConfig struct {
	SortFields  []sortField // sorts the user can choose; none means natural order only
	DefaultSort sortField
	ShowParent  bool // name each episode's show, for lists that mix shows
}

// listColumn is a scrollable, filterable list of collection items.
type listColumn struct {
	list       listView
	opts       columnConfig
	hasContent bool

	width, height int
	title         string
	collection    catalog.Collection

	feedback      collectionFeedback
	spinnerFrame  int
	libraryStates map[string]collectionFeedback // library rows only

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
		list:        listView{sortField: opts.DefaultSort},
		opts:        opts,
		title:       title,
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
			// Accept filter, blur input to allow navigation.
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
		c.list.filter(c.filterInput.Value())
		return cmd
	}

	page := c.list.rows
	switch keyMsg.String() {
	case "j", "down":
		c.list.move(1)
	case "k", "up":
		c.list.move(-1)
	case "g", "home":
		c.list.moveTo(0)
	case "G", "end":
		c.list.moveTo(c.list.len() - 1)
	case "ctrl+d":
		c.list.move(page / 2)
	case "ctrl+u":
		c.list.move(-page / 2)
	case "pgdown":
		c.list.move(page)
	case "pgup":
		c.list.move(-page)
	}
	return nil
}

func (c *listColumn) view(focused bool) string {
	style := inactiveBorder
	if focused {
		style = activeBorder
	}
	// Subtract frame (border) size so total rendered size equals c.width x c.height.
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

func (c *listColumn) selectedItem() media.ListItem { return c.list.selected() }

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

func (c *listColumn) isLoading() bool     { return c.feedback.Pending && !c.hasContent }
func (c *listColumn) isRefreshing() bool  { return c.feedback.Pending && c.hasContent }
func (c *listColumn) hasLoadFailed() bool { return !c.feedback.Pending && c.feedback.Error != nil }

// replaceItems swaps the column's content while preserving the user's view
// state: the selected item, sort, and filter all survive. On an empty column
// it initializes the default sort with the cursor at the top.
func (c *listColumn) replaceItems(items []media.ListItem) {
	if !c.hasContent {
		c.hasContent = true
		c.clearFilter()
		c.list = listView{rows: c.list.rows, sortField: c.opts.DefaultSort}
	}
	c.list.setItems(items)
}

// applySort orders the column. An active filter survives the re-sort.
func (c *listColumn) applySort(field sortField, dir sortDirection) { c.list.sortBy(field, dir) }

// selectByID selects the item with id. An empty id always succeeds.
func (c *listColumn) selectByID(id string) bool {
	return id == "" || c.list.selectID(id)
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
	c.list.filter("")
	c.resizeRows()
}

// resizeRows fits the list between the title, scroll indicators and filter bar.
func (c *listColumn) resizeRows() {
	rows := c.height - borderHeight - scrollIndicatorLines - 1 // -1 for title
	if c.filterActive {
		rows--
	}
	c.list.setRows(rows)
}

func (c *listColumn) renderContent() string {
	// Content width = column width - border (2 chars for left+right border).
	itemWidth := max(c.width-borderWidth, 10)

	// Title line; background refreshes show a spinner next to the title
	// while items stay visible.
	title := "  " + c.title
	if c.isRefreshing() && c.feedback.Activity.Visible {
		title = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " " + c.title
	}
	titleLine := accentStyle.Render(truncate(title, itemWidth))

	if c.isLoading() {
		spinner := spinnerFrames[c.spinnerFrame%len(spinnerFrames)]
		loadingLine := " "
		if c.feedback.Activity.Visible {
			loadingLine = dimStyle.Render(spinner + " Loading...")
		}
		return titleLine + "\n" + " " + "\n" + loadingLine + "\n" + " "
	}

	// Failed load: actionable dead-end instead of an infinite spinner.
	if c.hasLoadFailed() && !c.hasContent {
		failedLine := errorStyle.Render("✗ Failed to load")
		retryLine := dimStyle.Render("press r to retry")
		return titleLine + "\n" + " " + "\n" + failedLine + "\n" + retryLine
	}

	count := c.list.len()
	if count == 0 {
		emptyMsg := dimStyle.Render("No items")
		if c.filterActive && c.list.query != "" {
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

	end := min(c.list.offset+c.list.rows, count)
	lines := make([]string, 0, end-c.list.offset)
	for pos := c.list.offset; pos < end; pos++ {
		lines = append(lines, c.renderRow(c.list.at(pos), pos == c.list.cursor, itemWidth))
	}

	// Header and footer lines are always reserved to prevent layout shifts.
	header := " "
	if c.hasLoadFailed() {
		header = errorStyle.Render(truncate("Refresh failed · r to retry", itemWidth))
	} else if c.list.offset > 0 {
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
	if c.list.query == "" {
		return input
	}
	return input + dimStyle.Render(fmt.Sprintf(" [%d/%d]", c.list.len(), len(c.list.items)))
}

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// Layout constants for list columns
const (
	// Border adds 1 char on each side (left+right for width, top+bottom for height)
	borderWidth  = 2
	borderHeight = 2

	// Scroll indicators ("↑ more" and "↓ more") each take 1 line
	scrollIndicatorLines = 2
)

// columnConfig describe what a column offers. The zero value is a list in
// the server's natural order.
type columnConfig struct {
	SortFields  []sortField // sorts the user can choose; none means natural order only
	DefaultSort sortField
	ShowParent  bool // name each episode's show, for lists that mix shows
}

// listColumn is a scrollable, filterable list of collection items.
type listColumn struct {
	view       listView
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

// newListColumn creates an empty column
func newListColumn(title string, opts columnConfig) *listColumn {
	ti := textinput.New()
	ti.Placeholder = "type to filter..."
	ti.Prompt = "/ "
	ti.PromptStyle = filterPromptStyle
	ti.TextStyle = filterStyle

	return &listColumn{
		view:        listView{sortField: opts.DefaultSort},
		opts:        opts,
		title:       title,
		filterInput: ti,
	}
}

func (c *listColumn) Update(msg tea.Msg) (*listColumn, tea.Cmd) {
	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return c, nil
	}

	// Typing into the filter
	if c.IsFilterTyping() {
		switch keyMsg.String() {
		case "esc":
			c.clearFilter()
			return c, nil
		case "enter":
			// Accept filter, blur input to allow navigation
			c.filterInput.Blur()
			return c, nil
		case "backspace":
			if c.filterInput.Value() == "" {
				c.clearFilter()
				return c, nil
			}
		}
		var cmd tea.Cmd
		c.filterInput, cmd = c.filterInput.Update(msg)
		c.view.filter(c.filterInput.Value())
		return c, cmd
	}

	// Navigating filtered results
	if c.filterActive {
		switch keyMsg.String() {
		case "esc":
			c.clearFilter()
			return c, nil
		case "/":
			c.filterInput.Focus()
			return c, nil
		}
	}

	page := c.view.rows
	switch keyMsg.String() {
	case "j", "down":
		c.view.move(1)
	case "k", "up":
		c.view.move(-1)
	case "g", "home":
		c.view.moveTo(0)
	case "G", "end":
		c.view.moveTo(c.view.len() - 1)
	case "ctrl+d":
		c.view.move(page / 2)
	case "ctrl+u":
		c.view.move(-page / 2)
	case "pgdown":
		c.view.move(page)
	case "pgup":
		c.view.move(-page)
	}
	return c, nil
}

func (c *listColumn) View(focused bool) string {
	style := inactiveBorder
	if focused {
		style = activeBorder
	}
	// Subtract frame (border) size so total rendered size equals c.width x c.height
	frameW, frameH := style.GetFrameSize()
	return style.
		Width(c.width - frameW).
		Height(c.height - frameH).
		Render(c.renderContent())
}

func (c *listColumn) SetSize(width, height int) {
	c.width = width
	c.height = height
	c.resizeRows()
}

func (c *listColumn) Title() string { return c.title }

// SelectedItem returns the item under the cursor, or nil.
func (c *listColumn) SelectedItem() media.ListItem { return c.view.selected() }
func (c *listColumn) SelectedIndex() int           { return c.view.cursor }
func (c *listColumn) SetSelectedIndex(pos int)     { c.view.moveTo(pos) }
func (c *listColumn) ItemCount() int               { return c.view.len() }

func (c *listColumn) CanDrillInto() bool {
	item := c.SelectedItem()
	return item != nil && present(item).DrillDown
}

// SetFeedback receives the same presentation value used by library rows and the inspector.
func (c *listColumn) SetFeedback(feedback collectionFeedback) { c.feedback = feedback }
func (c *listColumn) IsLoading() bool                         { return c.feedback.Pending && !c.hasContent }
func (c *listColumn) IsRefreshing() bool                      { return c.feedback.Pending && c.hasContent }
func (c *listColumn) HasLoadFailed() bool                     { return !c.feedback.Pending && c.feedback.Error != nil }
func (c *listColumn) HasContent() bool                        { return c.hasContent }

// SetItems shows items as a fresh list: default sort, no filter, cursor at the top.
func (c *listColumn) SetItems(items []media.ListItem) {
	c.hasContent = true
	c.clearFilter()
	c.view = listView{rows: c.view.rows, sortField: c.opts.DefaultSort}
	c.view.setItems(items)
}

// ReplaceItems swaps the column's content while preserving the user's view
// state: the selected item, sort, and filter all survive. On a column with no
// prior content it behaves like SetItems.
func (c *listColumn) ReplaceItems(items []media.ListItem) {
	if !c.hasContent {
		c.SetItems(items)
		return
	}
	c.view.setItems(items)
}

// SortFields returns the sorts this column offers; nil means none.
func (c *listColumn) SortFields() []sortField { return c.opts.SortFields }

// ApplySort orders the column. An active filter survives the re-sort.
func (c *listColumn) ApplySort(field sortField, dir sortDirection) { c.view.sortBy(field, dir) }

// SortState returns the current sort field and direction
func (c *listColumn) SortState() (sortField, sortDirection) { return c.view.sortField, c.view.sortDir }

// SetLibraryStates updates the library summaries and activity (for library rows)
func (c *listColumn) SetLibraryStates(states map[string]collectionFeedback) {
	c.libraryStates = states
}

func (c *listColumn) SetSpinnerFrame(frame int)    { c.spinnerFrame = frame }
func (c *listColumn) SetShowWatchStatus(show bool) { c.showWatchStatus = show }

// SetShowLibraryCounts sets whether to keep library item counts visible after sync
func (c *listColumn) SetShowLibraryCounts(show bool) { c.showLibraryCounts = show }

// SelectedLibrary returns the selected library, if a library is selected.
func (c *listColumn) SelectedLibrary() *media.Library {
	lib, _ := c.SelectedItem().(*media.Library)
	return lib
}

// SelectedMediaItem returns the selected movie or episode, if one is selected.
func (c *listColumn) SelectedMediaItem() *media.Item {
	item, _ := c.SelectedItem().(*media.Item)
	return item
}

// SelectedPlaylist returns the selected playlist, if one is selected.
func (c *listColumn) SelectedPlaylist() *media.Playlist {
	playlist, _ := c.SelectedItem().(*media.Playlist)
	return playlist
}

// SetSelectedByID selects the item with id. An empty id always succeeds.
func (c *listColumn) SetSelectedByID(id string) bool {
	return id == "" || c.view.selectID(id)
}

// ToggleFilter activates the filter input
func (c *listColumn) ToggleFilter() {
	c.filterActive = true
	c.filterInput.Focus()
	c.resizeRows()
}

func (c *listColumn) IsFiltering() bool    { return c.filterActive }
func (c *listColumn) IsFilterTyping() bool { return c.filterActive && c.filterInput.Focused() }

// ClearFilter deactivates the filter and shows all items
func (c *listColumn) ClearFilter() { c.clearFilter() }

func (c *listColumn) clearFilter() {
	c.filterActive = false
	c.filterInput.SetValue("")
	c.filterInput.Blur()
	c.view.filter("")
	c.resizeRows()
}

// resizeRows fits the list between the title, scroll indicators and filter bar.
func (c *listColumn) resizeRows() {
	rows := c.height - borderHeight - scrollIndicatorLines - 1 // -1 for title
	if c.filterActive {
		rows--
	}
	c.view.setRows(rows)
}

func (c *listColumn) renderContent() string {
	// Content width = column width - border (2 chars for left+right border)
	itemWidth := max(c.width-borderWidth, 10)

	// Title line; background refreshes show a spinner next to the title
	// while items stay visible
	title := "  " + c.title
	if c.IsRefreshing() && c.feedback.Activity.Visible {
		title = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " " + c.title
	}
	titleLine := accentStyle.Render(truncate(title, itemWidth))

	if c.IsLoading() {
		spinner := spinnerFrames[c.spinnerFrame%len(spinnerFrames)]
		loadingLine := " "
		if c.feedback.Activity.Visible {
			loadingLine = dimStyle.Render(spinner + " Loading...")
		}
		return titleLine + "\n" + " " + "\n" + loadingLine + "\n" + " "
	}

	// Failed load: actionable dead-end instead of an infinite spinner
	if c.HasLoadFailed() && !c.hasContent {
		failedLine := errorStyle.Render("✗ Failed to load")
		retryLine := dimStyle.Render("press r to retry")
		return titleLine + "\n" + " " + "\n" + failedLine + "\n" + retryLine
	}

	count := c.view.len()
	if count == 0 {
		emptyMsg := dimStyle.Render("No items")
		if c.filterActive && c.view.query != "" {
			emptyMsg = dimStyle.Render("No matches")
		}
		header, footer := " ", " "
		if c.HasLoadFailed() {
			header = errorStyle.Render("Refresh failed")
			footer = dimStyle.Render("press r to retry")
		}
		content := titleLine + "\n" + header + "\n" + emptyMsg + "\n" + footer
		// Show the filter bar so the user can see what they're typing
		if c.filterActive {
			content += "\n" + c.renderFilterBar()
		}
		return content
	}

	end := min(c.view.offset+c.view.rows, count)
	lines := make([]string, 0, end-c.view.offset)
	for pos := c.view.offset; pos < end; pos++ {
		lines = append(lines, c.renderRow(c.view.at(pos), pos == c.view.cursor, itemWidth))
	}

	// Header and footer lines are always reserved to prevent layout shifts
	header := " "
	if c.HasLoadFailed() {
		header = errorStyle.Render(truncate("Refresh failed · r to retry", itemWidth))
	} else if c.view.offset > 0 {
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
	if c.view.query == "" {
		return input
	}
	return input + dimStyle.Render(fmt.Sprintf(" [%d/%d]", c.view.len(), len(c.view.items)))
}

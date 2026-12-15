package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type shortcut struct{ key, action string }

// actions lists shortcuts for this selection, with the most useful hints first.
func (m *Model) actions() []shortcut {
	c := m.topColumn()
	if c == nil {
		return nil
	}
	if c.isFilterTyping() {
		return []shortcut{{"Enter", "Apply"}, {"Esc", "Cancel"}}
	}
	var actions []shortcut
	if c.filterActive {
		actions = append(actions, shortcut{"Esc", "Clear filter"})
	}
	item := c.selectedMediaItem()
	if item != nil {
		label := "Play"
		if item.ResumePosition() > 0 {
			label = "Resume"
		}
		actions = append(actions, shortcut{"Enter", label})
	} else if c.selectedItem() != nil {
		actions = append(actions, shortcut{"Enter", "Open"})
	}
	switch c.kind {
	case colPlaylists:
		if pl := c.selectedPlaylist(); pl != nil && pl.CanDelete() {
			actions = append(actions, shortcut{"x", "Delete playlist"})
		}
		actions = append(actions, shortcut{"n", "New playlist"})
	case colPlaylistItems:
		if pl := m.currentPlaylist(); pl != nil && pl.CanEdit() && c.selectedListTarget() != nil {
			actions = append(actions, shortcut{"x", "Remove item"})
		}
	}
	if m.playlistTarget(c) != nil {
		actions = append(actions, shortcut{"Space", "Playlists"})
	}
	if item != nil {
		actions = append(actions, shortcut{"p", "Play from start"})
		actions = append(actions, shortcut{"w", "Mark watched"}, shortcut{"u", "Mark unwatched"})
	}
	return actions
}

func helpColumn(rows []shortcut) string {
	keyWidth := 0
	for _, row := range rows {
		keyWidth = max(keyWidth, lipgloss.Width(row.key))
	}
	var lines []string
	for _, row := range rows {
		key, action := row.key, row.action
		if key == "" {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, theme.surfaceAccent.Bold(true).Render(action))
			continue
		}
		lines = append(lines, theme.surfaceTitle.Bold(false).Render(pad(key, keyWidth+2))+theme.surfaceText.Render(action))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) navigationShortcuts() []shortcut {
	rows := []shortcut{{"", "Navigation"}, {"j k  ↓ ↑", "Move down / up"}}
	c := m.topColumn()
	if len(m.columns) > 1 {
		rows = append(rows, shortcut{"h ←", "Back"}, shortcut{"Backspace", "Back"})
	}
	if c != nil && c.selectedItem() != nil {
		label := "Open"
		if c.selectedMediaItem() != nil {
			label = "Play or resume"
		}
		rows = append(rows, shortcut{"l →", label})
	}
	rows = append(rows, []shortcut{
		{"g / Home", "First item"},
		{"G / End", "Last item"},
		{"PgUp/PgDn", "Move one page"},
		{"Ctrl+u/d", "Move half a page"},
		{"", "Search & view"},
		{"/", "Filter this list"},
		{"f", "Global search"},
	}...)
	if c != nil && len(c.opts.SortFields) > 0 {
		rows = append(rows, shortcut{"s", "Sort"})
	}
	return append(rows, []shortcut{
		{"i", "Toggle inspector"},
		{"b", "Toggle borders"},
		{"r", "Refresh view"},
		{"R", "Refresh all"},
	}...)
}

func (m *Model) helpLines() ([]string, bool) {
	left := helpColumn(m.navigationShortcuts())
	var rightRows []shortcut
	if actions := m.actions(); len(actions) > 0 {
		rightRows = append(rightRows, shortcut{"", "Actions"})
		rightRows = append(rightRows, actions...)
	}
	rightRows = append(rightRows, []shortcut{{"", "General"}, {"L", "Log out"}, {"q", "Quit"}, {"Ctrl+c", "Quit from anywhere"}}...)
	right := helpColumn(rightRows)

	frameW, frameH := theme.modalStyle.GetFrameSize()
	rows := max(1, m.height-frameH-2) // blank line and footer
	const gap = 6
	var content string
	if lipgloss.Width(left)+gap+lipgloss.Width(right) <= m.width-frameW {
		// Paint the padding before joining so no bare spaces inherit the terminal background.
		column := theme.surface.Height(max(lipgloss.Height(left), lipgloss.Height(right)))
		content = lipgloss.JoinHorizontal(lipgloss.Top, column.PaddingRight(gap).Render(left), column.Render(right))
	} else if lipgloss.Height(left)+1+lipgloss.Height(right) <= rows {
		content = left + "\n\n" + right
	} else {
		// Start the second column on a new page.
		rows = min(rows, lipgloss.Height(left))
		content = left + "\n" + right
	}
	lines := strings.Split(content, "\n")
	start := min(m.helpPage, (len(lines)-1)/rows) * rows
	end := min(start+rows, len(lines))
	return lines[start:end], end < len(lines)
}

func (m *Model) nextHelpPage() bool {
	_, more := m.helpLines()
	if more {
		m.helpPage++
	}
	return more
}

func (m *Model) renderHelp() string {
	lines, more := m.helpLines()
	hint := "Any key to close"
	if more {
		hint = "Space  next    Esc  close"
	}
	body := strings.Join(lines, "\n")
	return theme.modalStyle.MaxWidth(m.width).MaxHeight(m.height).Render(body + "\n\n" + theme.surfaceDim.Render(hint))
}

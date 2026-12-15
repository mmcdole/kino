package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type shortcut struct{ key, action string }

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

func (m *Model) helpLines() ([]string, bool) {
	left := helpColumn([]shortcut{
		{"", "Navigation"},
		{"j k  ↓ ↑", "Move down / up"},
		{"h l  ← →", "Back / open"},
		{"Backspace", "Go back"},
		{"g / Home", "First item"},
		{"G / End", "Last item"},
		{"PgUp/PgDn", "Move one page"},
		{"Ctrl+u/d", "Move half a page"},
		{"", "Search & view"},
		{"/", "Filter this list"},
		{"f", "Global search"},
		{"s", "Sort"},
		{"i", "Toggle inspector"},
		{"b", "Toggle borders"},
		{"r", "Refresh view"},
		{"R", "Refresh all"},
	})
	right := helpColumn([]shortcut{
		{"", "Playback"},
		{"Enter", "Play or resume"},
		{"p", "Play from start"},
		{"w", "Mark watched"},
		{"u", "Mark unwatched"},
		{"", "Playlists"},
		{"Space", "Manage playlists"},
		{"n", "New playlist"},
		{"x", "Delete or remove"},
		{"", "General"},
		{"Esc", "Cancel or close"},
		{"L", "Log out"},
		{"q", "Quit"},
		{"Ctrl+c", "Quit from anywhere"},
	})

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

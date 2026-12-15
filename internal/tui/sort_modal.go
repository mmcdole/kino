package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// sortSelection represents the user's sort choice
type sortSelection struct {
	Field     sortField
	Direction sortDirection
}

// sortModal is a small popup for choosing sort order
type sortModal struct {
	options     []sortField
	cursor      int
	activeField sortField
	activeDir   sortDirection
}

// open displays the modal with the given options and current sort state.
func (m *sortModal) open(options []sortField, activeField sortField, activeDir sortDirection) {
	m.options = options
	m.activeField = activeField
	m.activeDir = activeDir
	// Position cursor on the active field.
	m.cursor = 0
	for i, opt := range options {
		if opt == activeField {
			m.cursor = i
			break
		}
	}
}

// update processes a key press. outcomeSubmit carries the chosen sort.
func (m *sortModal) update(msg tea.KeyMsg) (outcome, sortSelection) {
	switch msg.String() {
	case "j", "down":
		if m.cursor < len(m.options)-1 {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case "left":
		// "h" deliberately excluded: everywhere else h means back/cancel,
		// so here it closes the modal instead of silently applying ascending sort.
		return outcomeSubmit, sortSelection{Field: m.options[m.cursor], Direction: sortAsc}
	case "l", "right":
		return outcomeSubmit, sortSelection{Field: m.options[m.cursor], Direction: sortDesc}
	case "enter":
		chosen := m.options[m.cursor]
		dir := defaultSortDirection(chosen)
		if chosen == m.activeField {
			if m.activeDir == sortAsc {
				dir = sortDesc
			} else {
				dir = sortAsc
			}
		}
		return outcomeSubmit, sortSelection{Field: chosen, Direction: dir}
	case "esc", "s", "h":
		return outcomeCancel, sortSelection{}
	}
	return outcomeContinue, sortSelection{}
}

// view renders the sort modal.
func (m *sortModal) view() string {
	if len(m.options) == 0 {
		return ""
	}

	var lines []string
	for i, opt := range m.options {
		selected := i == m.cursor
		isActive := opt == m.activeField

		// Build the line content
		var prefix string
		if isActive {
			prefix = "✓ "
		} else {
			prefix = "  "
		}

		label := opt.String()

		var suffix string
		if isActive {
			if m.activeDir == sortAsc {
				suffix = " ↑"
			} else {
				suffix = " ↓"
			}
		}

		text := prefix + label + suffix
		lines = append(lines, renderModalRow(text, 20, selected, isActive))
	}

	hintText := "← asc   desc →"
	hintPad := max((20-lipgloss.Width(hintText))/2, 0)
	hint := theme.dimStyle.Render(strings.Repeat(" ", hintPad) + hintText)
	content := strings.Join(lines, "\n") + "\n\n" + hint

	return theme.modalStyle.Padding(0, 1).Render(theme.modalTitleStyle.Render("Sort by") + "\n" + content)
}

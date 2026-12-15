package tui

import (
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// inputModal is a simple text input modal.
type inputModal struct {
	title string
	input textinput.Model
}

func newInputModal() inputModal {
	ti := textinput.New()
	ti.Placeholder = "Enter name..."
	ti.CharLimit = 50
	ti.Width = 30
	ti.Prompt = ""
	ti.TextStyle = theme.surfaceTitle.Bold(false)
	ti.PlaceholderStyle = theme.surfaceDim

	return inputModal{
		input: ti,
	}
}

// open displays the modal with a title, focuses the input, and starts cursor blink.
func (m *inputModal) open(title string) tea.Cmd {
	m.title = title
	m.input.SetValue("")
	return m.input.Focus()
}

func (m *inputModal) value() string { return m.input.Value() }

// update handles input events. outcomeSubmit means the value was entered.
func (m *inputModal) update(msg tea.Msg) (tea.Cmd, outcome) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		switch keyMsg.String() {
		case "enter":
			m.input.Blur()
			return nil, outcomeSubmit
		case "esc":
			m.input.Blur()
			return nil, outcomeCancel
		}
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd, outcomeContinue
}

func (m *inputModal) view() string {
	const modalWidth = 36

	field := theme.surface.Width(modalWidth)
	return theme.modalStyle.Render(lipgloss.JoinVertical(lipgloss.Left,
		theme.surfaceTitle.Width(modalWidth).Render(m.title),
		field.Render(""),
		field.Render(m.input.View()),
	))
}

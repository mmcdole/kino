package tui

import (
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// inputModal is a simple text input modal
type inputModal struct {
	title string
	input textinput.Model
}

// newInputModal creates a new input modal
func newInputModal() inputModal {
	ti := textinput.New()
	ti.Placeholder = "Enter name..."
	ti.CharLimit = 50
	ti.Width = 30
	ti.Prompt = ""
	ti.TextStyle = lipgloss.NewStyle().Foreground(whiteColor)
	ti.PlaceholderStyle = dimStyle

	return inputModal{
		input: ti,
	}
}

// Show displays the modal with a title
func (m *inputModal) Show(title string) {
	m.title = title
	m.input.SetValue("")
	m.input.Focus()
}

// Value returns the current input value
func (m inputModal) Value() string {
	return m.input.Value()
}

// Update handles input events. outcomeSubmit means the value was entered.
func (m inputModal) Update(msg tea.Msg) (inputModal, tea.Cmd, outcome) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		switch keyMsg.String() {
		case "enter":
			m.input.Blur()
			return m, nil, outcomeSubmit
		case "esc":
			m.input.Blur()
			return m, nil, outcomeCancel
		}
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd, outcomeContinue
}

// View renders the input modal
func (m inputModal) View() string {
	const modalWidth = 36

	titleStyle := lipgloss.NewStyle().
		Foreground(whiteColor).
		Bold(true).
		Width(modalWidth).
		Background(slateDark)

	inputStyle := lipgloss.NewStyle().
		Width(modalWidth).
		Background(slateDark)

	spacer := lipgloss.NewStyle().
		Width(modalWidth).
		Background(slateDark).
		Render("")

	content := lipgloss.JoinVertical(lipgloss.Left,
		titleStyle.Render(m.title),
		spacer,
		inputStyle.Render(m.input.View()),
	)

	modal := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(plexOrange).
		Background(slateDark).
		Padding(1, 2).
		Render(content)

	return modal
}

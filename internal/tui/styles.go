package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Theme color palette.
var (
	accentColor    = lipgloss.Color("#E5A00D")
	infoColor      = lipgloss.Color("#60A5FA")
	surfaceColor   = lipgloss.Color("#1F2937")
	highlightColor = lipgloss.Color("#374151")
	mutedColor     = lipgloss.Color("#6B7280")
	textColor      = lipgloss.Color("#9CA3AF")
	brightColor    = lipgloss.Color("#F9FAFB")
	successColor   = lipgloss.Color("#10B981")
	errorColor     = lipgloss.Color("#EF4444")
)

type rowState uint8

const (
	normalRow rowState = iota
	parentRow
	activeRow
)

type panelStyle struct {
	frame     lipgloss.Style
	heading   lipgloss.Style
	selection rowState
}

// Hidden borders preserve the same gutters, row count and wrapping.
func panelStyles(showBorders bool) (active, inactive panelStyle) {
	frame := lipgloss.NewStyle().Border(lipgloss.HiddenBorder())
	if showBorders {
		frame = frame.Border(lipgloss.RoundedBorder())
	}
	return panelStyle{frame.BorderForeground(accentColor), accentStyle.Bold(true), activeRow},
		panelStyle{frame.BorderForeground(mutedColor), subtitleStyle.Bold(true), parentRow}
}

// Text styles
var (
	titleStyle = lipgloss.NewStyle().
			Foreground(brightColor).
			Bold(true)

	subtitleStyle = lipgloss.NewStyle().
			Foreground(textColor)

	dimStyle = lipgloss.NewStyle().
			Foreground(mutedColor)

	accentStyle = lipgloss.NewStyle().
			Foreground(accentColor)

	errorStyle = lipgloss.NewStyle().
			Foreground(errorColor)

	// alertStyle marks persistent, actionable notices (bold to stand apart
	// from transient errors).
	alertStyle = lipgloss.NewStyle().
			Foreground(errorColor).
			Bold(true)

	successStyle = lipgloss.NewStyle().
			Foreground(successColor)
)

// Modal styles
var (
	modalStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accentColor).
			Padding(1, 2).
			Background(surfaceColor)

	modalTitleStyle = lipgloss.NewStyle().
			Foreground(brightColor).
			Bold(true).
			MarginBottom(1)
)

// spinnerFrames contains the animation frames for the loading spinner
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

var filterPromptStyle = lipgloss.NewStyle().
	Foreground(accentColor).
	Bold(true)

// truncate truncates a string to the given display width with ellipsis.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	if width <= 3 {
		return ansi.Truncate(s, width, "")
	}
	return ansi.Truncate(s, width, "...")
}

// pad pads or truncates a string to the given display width.
func pad(s string, width int) string {
	w := ansi.StringWidth(s)
	if w >= width {
		return ansi.Truncate(s, width, "")
	}
	return s + strings.Repeat(" ", width-w)
}

// renderModalRow styles a padded row inside a modal.
func renderModalRow(text string, width int, selected, active bool) string {
	style := lipgloss.NewStyle()
	switch {
	case selected:
		style = style.Foreground(brightColor).Background(highlightColor)
	case active:
		style = style.Foreground(accentColor)
	default:
		style = style.Foreground(textColor)
	}
	return style.Render(pad(text, width))
}

func (state rowState) style() lipgloss.Style {
	switch state {
	case activeRow:
		return titleStyle.Background(highlightColor)
	case parentRow:
		return lipgloss.NewStyle().Foreground(brightColor).Background(lipgloss.Color("#292E36"))
	default:
		return subtitleStyle
	}
}

func renderListRow(parts []rowPart, state rowState, width int) string {
	margin := state.style().Render(" ")
	return margin + renderRowParts(parts, state, width-2) + margin
}

func renderRowParts(parts []rowPart, state rowState, width int) string {
	var row strings.Builder
	base := state.style()
	for _, part := range parts {
		style := base
		if part.Foreground != nil {
			style = style.Foreground(*part.Foreground).Bold(false)
		}
		row.WriteString(style.Render(part.Text))
		width -= lipgloss.Width(part.Text)
	}
	if width > 0 {
		row.WriteString(base.Render(strings.Repeat(" ", width)))
	}
	return row.String()
}

// rowPart represents a part of a row with optional foreground color.
type rowPart struct {
	Text       string
	Foreground *lipgloss.Color
}

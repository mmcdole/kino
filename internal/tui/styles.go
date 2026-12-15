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

type panelStyle struct {
	frame   lipgloss.Style
	heading lipgloss.Style
}

// Hidden borders preserve the same gutters, row count and wrapping.
func panelStyles(borderless bool) (active, inactive panelStyle) {
	if borderless {
		frame := lipgloss.NewStyle().Border(lipgloss.HiddenBorder())
		return panelStyle{frame, accentStyle}, panelStyle{frame, dimStyle}
	}
	frame := lipgloss.NewStyle().Border(lipgloss.RoundedBorder())
	return panelStyle{frame.BorderForeground(accentColor), accentStyle},
		panelStyle{frame.BorderForeground(mutedColor), accentStyle}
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

// Raw watch status characters (unstyled)
const (
	unplayedChar   = "●"
	inProgressChar = "◐"
	playedChar     = "✓"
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

// renderListRow renders a complete list row with uniform background when selected.
// Each part is styled explicitly to avoid ANSI reset code issues.
// Nil Foreground uses the default foreground color.
func renderListRow(parts []rowPart, selected bool, width int) string {
	margin := " "
	if selected {
		margin = lipgloss.NewStyle().Background(highlightColor).Render(margin)
	}
	return margin + renderRowParts(parts, selected, width-2) + margin
}

func renderRowParts(parts []rowPart, selected bool, width int) string {
	var result string
	visibleLen := 0

	for _, part := range parts {
		style := lipgloss.NewStyle()
		if part.Foreground != nil {
			style = style.Foreground(*part.Foreground)
		} else if selected {
			style = style.Foreground(brightColor)
		} else {
			style = style.Foreground(textColor)
		}
		if selected {
			style = style.Background(highlightColor)
		}
		result += style.Render(part.Text)
		visibleLen += lipgloss.Width(part.Text)
	}

	// Pad the rest of the row.
	paddingNeeded := width - visibleLen
	if paddingNeeded > 0 {
		padStyle := lipgloss.NewStyle()
		if selected {
			padStyle = padStyle.Background(highlightColor)
		}
		result += padStyle.Render(strings.Repeat(" ", paddingNeeded))
	}

	return result
}

// rowPart represents a part of a row with optional foreground color.
type rowPart struct {
	Text       string
	Foreground *lipgloss.Color
}

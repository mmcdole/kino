package tui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// Color palette
var (
	plexOrange = lipgloss.Color("#E5A00D")
	slateDark  = lipgloss.Color("#1F2937")
	slateLight = lipgloss.Color("#374151")
	dimGray    = lipgloss.Color("#6B7280")
	lightGray  = lipgloss.Color("#9CA3AF")
	whiteColor      = lipgloss.Color("#F9FAFB")
	greenColor      = lipgloss.Color("#10B981")
	redColor        = lipgloss.Color("#EF4444")
)

// Borders
var (
	activeBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(plexOrange)

	inactiveBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(dimGray)
)

// Text styles
var (
	titleStyle = lipgloss.NewStyle().
			Foreground(whiteColor).
			Bold(true)

	subtitleStyle = lipgloss.NewStyle().
			Foreground(lightGray)

	dimStyle = lipgloss.NewStyle().
			Foreground(dimGray)

	accentStyle = lipgloss.NewStyle().
			Foreground(plexOrange)

	errorStyle = lipgloss.NewStyle().
			Foreground(redColor)

	// alertStyle marks persistent, actionable notices (bold to stand apart
	// from transient errors)
	alertStyle = lipgloss.NewStyle().
			Foreground(redColor).
			Bold(true)

	successStyle = lipgloss.NewStyle().
			Foreground(greenColor)
)

// Raw watch status characters (unstyled)
const (
	unplayedChar   = "●"
	inProgressChar = "◐"
	playedChar     = "✓"
)

// Watch status indicator styles
var (
	unplayedStyle   = lipgloss.NewStyle().Foreground(plexOrange)
	inProgressStyle = lipgloss.NewStyle().Foreground(plexOrange)
	playedStyle     = lipgloss.NewStyle().Foreground(greenColor)
)

// List item styles
var (
	selectedItemStyle = lipgloss.NewStyle().
				Foreground(whiteColor).
				Background(slateLight).
				Padding(0, 1)

	normalItemStyle = lipgloss.NewStyle().
			Foreground(lightGray).
			Padding(0, 1)
)

// Modal styles
var (
	modalStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(plexOrange).
			Padding(1, 2).
			Background(slateDark)

	modalTitleStyle = lipgloss.NewStyle().
			Foreground(whiteColor).
			Bold(true).
			MarginBottom(1)
)

// Badge styles
var (
	dimBadgeStyle = lipgloss.NewStyle().
		Foreground(lightGray).
		Background(slateLight).
		Padding(0, 1)
)

// Spinner style
var (
	spinnerStyle = lipgloss.NewStyle().
		Foreground(plexOrange)
)

// spinnerFrames contains the animation frames for the loading spinner
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Filter styles
var (
	filterStyle = lipgloss.NewStyle().
			Foreground(plexOrange)

	filterPromptStyle = lipgloss.NewStyle().
				Foreground(plexOrange).
				Bold(true)
)

// Helper functions

// truncate truncates a string to the given display width with ellipsis.
// Display-width aware: byte slicing splits multibyte runes (mojibake) and
// miscounts CJK/emoji cell widths.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= width {
		return s
	}
	if width <= 3 {
		return runewidth.Truncate(s, width, "")
	}
	return runewidth.Truncate(s, width, "...")
}

// pad pads a string to the given display width
func pad(s string, width int) string {
	if runewidth.StringWidth(s) >= width {
		return runewidth.Truncate(s, width, "")
	}
	return runewidth.FillRight(s, width)
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}

// renderListRow renders a complete list row with uniform background when selected.
// This function styles each part explicitly to avoid ANSI reset code issues.
// parts is a slice of {text, fgColor} pairs. Use nil for default foreground.
func renderListRow(parts []rowPart, selected bool, width int) string {
	bg := slateLight
	defaultFg := lightGray
	selectedFg := whiteColor

	var result string
	visibleLen := 0

	for _, part := range parts {
		style := lipgloss.NewStyle()
		if part.Foreground != nil {
			style = style.Foreground(*part.Foreground)
		} else if selected {
			style = style.Foreground(selectedFg)
		} else {
			style = style.Foreground(defaultFg)
		}
		if selected {
			style = style.Background(bg)
		}
		result += style.Render(part.Text)
		visibleLen += lipgloss.Width(part.Text)
	}

	// Add padding to fill width (subtract 2 for left/right margin)
	paddingNeeded := width - visibleLen - 2
	if paddingNeeded > 0 {
		padStyle := lipgloss.NewStyle()
		if selected {
			padStyle = padStyle.Background(bg)
		}
		result += padStyle.Render(spaces(paddingNeeded))
	}

	// Add margins
	marginStyle := lipgloss.NewStyle()
	if selected {
		marginStyle = marginStyle.Background(bg)
	}
	margin := marginStyle.Render(" ")

	return margin + result + margin
}

// rowPart represents a part of a row with optional foreground color
type rowPart struct {
	Text       string
	Foreground *lipgloss.Color
}

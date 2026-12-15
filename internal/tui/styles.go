package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var theme styles

type styles struct {
	borders             bool
	watched, inProgress string
	accentColor         lipgloss.Color
	infoColor           lipgloss.Color
	surfaceColor        lipgloss.Color
	highlightColor      lipgloss.Color
	mutedColor          lipgloss.Color
	textColor           lipgloss.Color
	brightColor         lipgloss.Color
	successColor        lipgloss.Color
	errorColor          lipgloss.Color
	parentColor         lipgloss.Color
	titleStyle          lipgloss.Style
	subtitleStyle       lipgloss.Style
	dimStyle            lipgloss.Style
	accentStyle         lipgloss.Style
	errorStyle          lipgloss.Style
	alertStyle          lipgloss.Style
	successStyle        lipgloss.Style
	modalStyle          lipgloss.Style
	modalTitleStyle     lipgloss.Style
	filterPromptStyle   lipgloss.Style
	surface             lipgloss.Style
	surfaceTitle        lipgloss.Style
	surfaceDim          lipgloss.Style
	surfaceAccent       lipgloss.Style
	surfaceText         lipgloss.Style
	searchMatch         lipgloss.Style
	selectedText        lipgloss.Style
}

func newStyles(cfg themeConfig) styles {
	t := styles{borders: cfg.Borders, watched: cfg.Watched, inProgress: cfg.InProgress}
	base := lipgloss.NewStyle()
	t.accentColor = cfg.Colors["accent"]
	t.infoColor = cfg.Colors["info"]
	t.surfaceColor = cfg.Colors["surface"]
	t.highlightColor = cfg.Colors["selection"]
	t.mutedColor = cfg.Colors["muted"]
	t.textColor = cfg.Colors["text"]
	t.brightColor = cfg.Colors["bright"]
	t.successColor = cfg.Colors["success"]
	t.errorColor = cfg.Colors["error"]
	t.parentColor = cfg.Colors["parent_selection"]
	t.titleStyle = base.Foreground(t.brightColor).Bold(true)
	t.subtitleStyle = base.Foreground(t.textColor)
	t.dimStyle = base.Foreground(t.mutedColor)
	t.accentStyle = base.Foreground(t.accentColor)
	t.errorStyle = base.Foreground(t.errorColor)
	t.alertStyle = t.errorStyle.Bold(true)
	t.successStyle = base.Foreground(t.successColor)
	t.modalStyle = t.subtitleStyle.Background(t.surfaceColor).Padding(1, 2)
	t.modalTitleStyle = t.titleStyle.MarginBottom(1)
	t.filterPromptStyle = t.accentStyle.Bold(true)
	t.surface = base.Background(t.surfaceColor)
	t.surfaceTitle = t.titleStyle.Background(t.surfaceColor)
	t.surfaceDim = t.dimStyle.Background(t.surfaceColor)
	t.surfaceAccent = t.accentStyle.Background(t.surfaceColor)
	t.surfaceText = t.subtitleStyle.Background(t.surfaceColor)
	t.searchMatch = t.surfaceAccent.Bold(true)
	t.selectedText = base.Foreground(t.brightColor).Background(t.highlightColor)
	return t
}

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
	return panelStyle{frame.BorderForeground(theme.accentColor), theme.accentStyle.Bold(true), activeRow},
		panelStyle{frame.BorderForeground(theme.mutedColor), theme.subtitleStyle.Bold(true), parentRow}
}

// spinnerFrames contains the animation frames for the loading spinner
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// truncate truncates a string to the given display width with ellipsis.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= width {
		return s
	}
	return withEllipsis(s, width)
}

func withEllipsis(s string, width int) string {
	return strings.TrimRight(ansi.Truncate(s, width-1, ""), " .…") + "…"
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
		style = style.Foreground(theme.brightColor).Background(theme.highlightColor)
	case active:
		style = style.Foreground(theme.accentColor)
	default:
		style = style.Foreground(theme.textColor)
	}
	return style.Render(pad(text, width))
}

func (state rowState) style() lipgloss.Style {
	switch state {
	case activeRow:
		return theme.titleStyle.Background(theme.highlightColor)
	case parentRow:
		return lipgloss.NewStyle().Foreground(theme.brightColor).Background(theme.parentColor)
	default:
		return theme.subtitleStyle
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
		row.WriteString(part.render(style))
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
	Matches    []int
}

func (p rowPart) truncated(width int) rowPart {
	text := truncate(p.Text, width)
	if len(p.Matches) > 0 && text != p.Text {
		end := utf8.RuneCountInString(text) - 1 // exclude the ellipsis
		for len(p.Matches) > 0 && p.Matches[len(p.Matches)-1] >= end {
			p.Matches = p.Matches[:len(p.Matches)-1]
		}
	}
	p.Text = text
	return p
}

// Highlight contiguous runs without changing the selection background.
func (p rowPart) render(base lipgloss.Style) string {
	if len(p.Matches) == 0 {
		return base.Render(p.Text)
	}
	accent := base.Foreground(theme.accentColor).Bold(true)
	var out strings.Builder
	text := []rune(p.Text)
	pos := 0
	for len(p.Matches) > 0 {
		start := p.Matches[0]
		if start >= len(text) {
			break
		}
		end := start + 1
		p.Matches = p.Matches[1:]
		for len(p.Matches) > 0 && p.Matches[0] == end && end < len(text) {
			end++
			p.Matches = p.Matches[1:]
		}
		if pos < start {
			out.WriteString(base.Render(string(text[pos:start])))
		}
		out.WriteString(accent.Render(string(text[start:end])))
		pos = end
	}
	if pos < len(text) {
		out.WriteString(base.Render(string(text[pos:])))
	}
	return out.String()
}

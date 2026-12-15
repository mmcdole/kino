package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Only notices have a lifetime. Derive hints and activity from the current frame.
type footer struct {
	notice notice
	seq    int
}

type footerContext struct {
	actions          []shortcut
	typing           bool
	pending, syncing int
	frame            int
}

func (m *Model) renderFooter() string {
	c := m.topColumn()
	return m.footer.view(m.width, footerContext{
		actions: m.actions(),
		typing:  c != nil && c.isFilterTyping(),
		pending: len(m.pending),
		syncing: m.activeSyncCount(),
		frame:   m.spinnerFrame,
	})
}

func (f footer) view(width int, ctx footerContext) string {
	if width <= 0 {
		return ""
	}
	// One frame cell and two status cells precede the Libraries label.
	const inset = "   "
	if width >= minActiveWidth {
		return inset + f.line(width-len(inset), ctx)
	}
	return f.line(width, ctx)
}

func (f footer) line(width int, ctx footerContext) string {
	if f.notice.Kind == noticeAlert {
		return f.notice.view(width, shortcut{"Esc", "dismiss"}.hint())
	}
	var right string
	if !ctx.typing && width >= 6 {
		right = shortcut{"?", "help"}.hint()
	}
	for _, job := range []struct {
		count int
		label string
	}{{ctx.pending, "pending"}, {ctx.syncing, "syncing"}} {
		if job.count == 0 {
			continue
		}
		text := renderSpinner(ctx.frame) + theme.dimStyle.Render(fmt.Sprintf(" %d %s", job.count, job.label))
		if right != "" {
			text += "   " + right
		}
		if lipgloss.Width(text) <= width {
			right = text
		}
	}
	if f.notice.Text != "" {
		return f.notice.view(width, right)
	}
	return footerLine(width, ctx.actions, right)
}

func (s shortcut) hint() string {
	return theme.accentStyle.Render(s.key) + theme.dimStyle.Render(" "+strings.ToLower(s.action))
}

// Drop whole hints as activity takes up space on the right.
func footerLine(width int, hints []shortcut, right string) string {
	available := width - lipgloss.Width(right)
	var left string
	for _, hint := range hints[:min(len(hints), 2)] {
		next := hint.hint()
		if left != "" {
			next = left + "   " + next
		}
		if lipgloss.Width(next)+2 > available {
			break
		}
		left = next
	}
	return left + strings.Repeat(" ", available-lipgloss.Width(left)) + right
}

func (n notice) view(width int, right string) string {
	style := theme.dimStyle
	switch n.Kind {
	case noticeAlert:
		style = theme.alertStyle
	case noticeError:
		style = theme.errorStyle
	case noticeSuccess:
		style = theme.successStyle
	}
	text := strings.Join(strings.Fields(ansi.Strip(n.Text)), " ")
	if lipgloss.Width(text)+2+lipgloss.Width(right) > width && (n.Kind != noticeAlert || width < 20) {
		right = ""
	}
	available := width - lipgloss.Width(right)
	if right != "" {
		available -= 2
	}
	left := style.Render(truncate(text, available))
	return left + strings.Repeat(" ", width-lipgloss.Width(left)-lipgloss.Width(right)) + right
}

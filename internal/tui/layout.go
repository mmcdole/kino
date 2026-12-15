package tui

import "github.com/charmbracelet/lipgloss"

const (
	chromeHeight      = 1 // footer
	minContextWidth   = 15
	minActiveWidth    = 26
	minInspectorWidth = 22
	maxInspectorWidth = 66 // keep synopsis lines readable on wide screens
)

// columnLayout holds calculated column widths for the View
type columnLayout struct {
	grandparentWidth int // 0 if not shown
	parentWidth      int // 0 if not shown
	activeWidth      int
	inspectorWidth   int // 0 if not shown
}

// Fit short navigation lists to their labels. Measure all rows so scrolling
// and filtering never change the width. Media lists use their full allowance.
func (c *listColumn) contextWidth(available, limit int) int {
	if available < minContextWidth {
		return 0
	}
	limit = min(available, max(minContextWidth, limit))
	if c.kind != colLibraries && c.kind != colSeasons {
		return limit
	}
	width := minContextWidth
	for _, item := range c.items {
		label := displayTitle(item)
		if c.kind == colLibraries {
			label = c.libraryLabel(item.GetID(), label)
		}
		// Two margins and two cells for the status indicator.
		width = max(width, lipgloss.Width(label)+borderWidth+4)
		if width >= limit {
			return limit
		}
	}
	return width
}

// Keep the active list and inspector readable before spending space on
// ancestors. Hidden columns stay in the stack for back navigation.
func (m *Model) calculateColumnLayout(width int) columnLayout {
	top := len(m.columns) - 1
	var layout columnLayout
	remaining := width
	if m.showInspector && width >= minActiveWidth+minInspectorWidth {
		if top == 0 {
			layout.activeWidth = max(minActiveWidth, width*40/100)
			layout.inspectorWidth = width - layout.activeWidth
			return layout
		}
		if top > 0 {
			budget := width - minActiveWidth - minInspectorWidth
			layout.parentWidth = m.columns[top-1].contextWidth(budget, width/4)
			remaining -= layout.parentWidth
		}
		layout.inspectorWidth = min(maxInspectorWidth, max(minInspectorWidth, remaining*42/100))
		remaining -= layout.inspectorWidth
	} else if top > 0 {
		layout.parentWidth = m.columns[top-1].contextWidth(remaining-minActiveWidth, width/3)
		remaining -= layout.parentWidth
		if top > 1 {
			// A compact season list leaves room for the show titles beside it.
			layout.grandparentWidth = m.columns[top-2].contextWidth(remaining-minActiveWidth, remaining*40/100)
			remaining -= layout.grandparentWidth
		}
	}
	layout.activeWidth = remaining
	return layout
}

// updateLayout updates component sizes based on window size
func (m *Model) updateLayout() {
	if m.width == 0 || m.height == 0 {
		return
	}

	contentHeight := m.height - chromeHeight
	m.searchModal.setSize(m.width, m.height)
	m.playlistModal.setWidth(m.width)

	stackLen := len(m.columns)
	if stackLen == 0 {
		return
	}

	layout := m.calculateColumnLayout(m.width)
	m.layout = layout
	topIdx := stackLen - 1

	if layout.grandparentWidth > 0 {
		m.columns[topIdx-2].setSize(layout.grandparentWidth, contentHeight)
	}
	if layout.parentWidth > 0 {
		m.columns[topIdx-1].setSize(layout.parentWidth, contentHeight)
	}
	m.columns[topIdx].setSize(layout.activeWidth, contentHeight)
	if layout.inspectorWidth > 0 {
		m.inspector.setSize(layout.inspectorWidth, contentHeight)
	}
}

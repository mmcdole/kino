package tui

// Layout proportions for Miller Columns
const (
	// 3-Column Smart Ratios (inspector visible)
	parentColumnPercent3   = 25 // Parent context
	inspectorColumnPercent = 30 // inspector (summary)

	// 3-Column Focus Mode (inspector hidden) - show more navigation context
	grandparentColumnPercent = 25 // Grandparent context
	parentColumnPercent2     = 30 // Parent context

	// Root level (single column + inspector)
	rootColumnPercent = 40

	minColumnWidth = 15

	// Vertical layout: single footer line
	chromeHeight = 1
)

// columnLayout holds calculated column widths for the View
type columnLayout struct {
	grandparentWidth int // 0 if not shown
	parentWidth      int // 0 if not shown
	activeWidth      int
	inspectorWidth   int // 0 if not shown
}

// calculateColumnLayout computes column widths based on stack depth and inspector visibility
func (m *Model) calculateColumnLayout(availableWidth int) columnLayout {
	stackLen := len(m.columns)
	layout := columnLayout{}

	applyMin := func(width int) int {
		return max(width, minColumnWidth)
	}

	switch {
	case stackLen == 0:
		layout.activeWidth = availableWidth
	case stackLen == 1 && m.showInspector:
		layout.activeWidth = applyMin(availableWidth * rootColumnPercent / 100)
		layout.inspectorWidth = max(0, availableWidth-layout.activeWidth)
	case stackLen == 1:
		layout.activeWidth = availableWidth
	case m.showInspector:
		// 2+ columns with inspector: [Parent | Active | Inspector]
		layout.parentWidth = applyMin(availableWidth * parentColumnPercent3 / 100)
		layout.inspectorWidth = applyMin(availableWidth * inspectorColumnPercent / 100)
		layout.activeWidth = applyMin(availableWidth - layout.parentWidth - layout.inspectorWidth)
	case stackLen == 2:
		// [Parent | Active]
		layout.parentWidth = applyMin(availableWidth * parentColumnPercent2 / 100)
		layout.activeWidth = applyMin(availableWidth - layout.parentWidth)
	default:
		// 3+ columns without inspector: [Grandparent | Parent | Active]
		layout.grandparentWidth = applyMin(availableWidth * grandparentColumnPercent / 100)
		layout.parentWidth = applyMin(availableWidth * parentColumnPercent2 / 100)
		layout.activeWidth = applyMin(availableWidth - layout.grandparentWidth - layout.parentWidth)
	}

	return layout
}

// updateLayout updates component sizes based on window size
func (m *Model) updateLayout() {
	if m.width == 0 || m.height == 0 {
		return
	}

	contentHeight := m.height - chromeHeight
	m.globalSearch.SetSize(m.width, m.height)
	m.playlistModal.SetWidth(m.width)

	stackLen := len(m.columns)
	if stackLen == 0 {
		return
	}

	layout := m.calculateColumnLayout(m.width)
	topIdx := stackLen - 1

	if layout.grandparentWidth > 0 {
		m.columns[topIdx-2].SetSize(layout.grandparentWidth, contentHeight)
	}
	if layout.parentWidth > 0 {
		m.columns[topIdx-1].SetSize(layout.parentWidth, contentHeight)
	}
	m.columns[topIdx].SetSize(layout.activeWidth, contentHeight)
	if layout.inspectorWidth > 0 {
		m.inspector.SetSize(layout.inspectorWidth, contentHeight)
	}
}

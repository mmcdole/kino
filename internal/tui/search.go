package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// refreshSearch updates global search results synchronously from the in-memory
// index for the current query.
func (m *Model) refreshSearch() {
	query := m.searchModal.query()
	if query == "" {
		m.searchModal.setResults(nil)
		return
	}
	m.searchModal.setResults(m.searchIndex.Search(query, m.libraries))
}

func (m *Model) navigateToSearchResult(item search.Entry) tea.Cmd {
	m.pendingSelect = nil
	m.cancelPendingModal()
	m.popTo(1)
	lib := m.findLibrary(item.LibraryID)
	if lib == nil {
		return m.notify(noticeError, "Library no longer available")
	}
	m.libraryColumn().selectByID(lib.ID)
	col := catalog.Library(*lib)
	m.pendingSelect = &pendingSelect{key: col.Key(), id: item.Item.GetID(), open: item.Type == media.TypeShow}
	return tea.Batch(m.pushColumn(col, lib.Name), m.trySelect(col.Key(), false))
}

// searchModal is the command-palette style fuzzy search modal.
type searchModal struct {
	resultsQuery string
	input        textinput.Model
	results      []search.Result
	cursor       int
	offset       int
	width        int
	height       int
}

var (
	searchBgStyle             = lipgloss.NewStyle().Background(surfaceColor)
	searchTitleStyle          = lipgloss.NewStyle().Foreground(brightColor).Bold(true).Background(surfaceColor)
	searchDimStyle            = lipgloss.NewStyle().Foreground(mutedColor).Background(surfaceColor)
	searchHintKeyStyle        = lipgloss.NewStyle().Foreground(textColor).Background(surfaceColor)
	searchAccentBgStyle       = lipgloss.NewStyle().Foreground(accentColor).Background(surfaceColor)
	searchNormalStyle         = lipgloss.NewStyle().Foreground(textColor).Background(surfaceColor)
	searchMatchStyle          = lipgloss.NewStyle().Foreground(accentColor).Background(surfaceColor).Bold(true)
	searchSelectedNormalStyle = lipgloss.NewStyle().Foreground(brightColor).Background(highlightColor)
	searchSelectedMatchStyle  = lipgloss.NewStyle().Foreground(accentColor).Background(highlightColor).Bold(true)
)

func newSearchModal() searchModal {
	ti := textinput.New()
	ti.Placeholder = "Search movies & shows..."
	ti.CharLimit = 100
	ti.Prompt = "❯ "
	ti.PromptStyle = lipgloss.NewStyle().Foreground(accentColor).Bold(true).Background(surfaceColor)
	ti.TextStyle = lipgloss.NewStyle().Foreground(brightColor).Background(surfaceColor)
	ti.PlaceholderStyle = searchDimStyle
	ti.Cursor.TextStyle = ti.TextStyle

	return searchModal{
		input: ti,
	}
}

// reset clears the query and results, focuses the input, and starts cursor blink.
func (m *searchModal) reset() tea.Cmd {
	m.resultsQuery = ""
	m.input.Focus()
	m.input.SetValue("")
	m.setSize(m.width, m.height)
	m.results = nil
	m.cursor = 0
	m.offset = 0
	return textinput.Blink
}

// setResults replaces the results, preserving selection when the same query is reindexed.
func (m *searchModal) setResults(results []search.Result) {
	var selected *search.Entry
	if m.resultsQuery == m.query() && m.cursor < len(m.results) {
		selected = &m.results[m.cursor].Entry
	}
	m.results = results
	m.resultsQuery = m.query()
	m.cursor = 0
	if selected != nil {
		for i, result := range results {
			if result.LibraryID == selected.LibraryID && result.Type == selected.Type && result.Item.GetID() == selected.Item.GetID() {
				m.cursor = i
				break
			}
		}
	} else {
		m.offset = 0
	}
	m.ensureVisible(m.layout().rows)
}

// setSize fits the input and result viewport to the terminal.
func (m *searchModal) setSize(width, height int) {
	m.width = max(0, width)
	m.height = max(0, height)
	layout := m.layout()
	m.input.Width = max(1, layout.width-lipgloss.Width(m.input.Prompt)-1)
	m.input.SetCursor(m.input.Position())
	m.ensureVisible(layout.rows)
}

func (m *searchModal) query() string { return m.input.Value() }

func (m *searchModal) selected() *search.Entry {
	if len(m.results) == 0 || m.cursor >= len(m.results) {
		return nil
	}
	return &m.results[m.cursor].Entry
}

// update handles messages. outcomeSubmit means a result was chosen.
func (m *searchModal) update(msg tea.Msg) (tea.Cmd, outcome) {
	resultCount := len(m.results)

	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		switch keyMsg.String() {
		case "esc":
			m.input.Blur()
			return nil, outcomeCancel

		case "enter":
			if m.selected() != nil {
				return nil, outcomeSubmit
			}
			return nil, outcomeContinue

		case "down", "ctrl+n":
			if m.cursor < resultCount-1 {
				m.cursor++
				m.ensureVisible(m.layout().rows)
			}
			return nil, outcomeContinue

		case "up", "ctrl+p":
			if m.cursor > 0 {
				m.cursor--
				m.ensureVisible(m.layout().rows)
			}
			return nil, outcomeContinue

		case "pgdown":
			if resultCount > 0 {
				rows := max(1, m.layout().rows)
				m.cursor = min(resultCount-1, m.cursor+rows)
				m.ensureVisible(rows)
			}
			return nil, outcomeContinue

		case "pgup":
			if resultCount > 0 {
				rows := max(1, m.layout().rows)
				m.cursor = max(0, m.cursor-rows)
				m.ensureVisible(rows)
			}
			return nil, outcomeContinue
		}
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd, outcomeContinue
}

func (m *searchModal) ensureVisible(maxVisible int) {
	maxVisible = max(1, maxVisible)
	m.offset = min(m.offset, max(0, len(m.results)-maxVisible))
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+maxVisible {
		m.offset = m.cursor - maxVisible + 1
	}
}

type searchLayout struct {
	width, height int
	inputRow      int
	resultsStart  int
	rows          int
	dividers      bool
}

// Geometry depends on terminal size so query and result changes cannot move the modal.
func (m *searchModal) layout() searchLayout {
	frameWidth, frameHeight := modalStyle.GetFrameSize()
	width := min(76, max(44, m.width*2/3), max(0, m.width-4))
	height := min(23, max(0, m.height-2))
	l := searchLayout{
		width:  max(1, width-frameWidth),
		height: max(1, height-frameHeight),
	}
	if l.height >= 9 {
		// Header (0), blank (1), input (2), divider (3), results (4..h-3), divider (h-2), footer (h-1)
		l.inputRow = 2
		l.resultsStart = 4
		l.rows = l.height - 6
		l.dividers = true
	} else {
		// Compact: header (0), input (1), results (2..h-2), footer (h-1)
		l.inputRow = 1
		l.resultsStart = 2
		l.rows = max(0, l.height-3)
	}
	return l
}

// view renders the modal; its parent owns placement on the screen.
func (m *searchModal) view() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	if m.width < 12 || m.height < 9 {
		return ansi.Truncate("Global Search", m.width, "")
	}
	l := m.layout()
	blank := searchBgStyle.Render(strings.Repeat(" ", l.width))
	divider := searchDimStyle.Render(strings.Repeat("─", l.width))

	lines := make([]string, l.height)
	for i := range lines {
		lines[i] = blank
	}

	lines[0] = m.renderHeader(l.width)
	lines[l.inputRow] = fillLine(m.input.View(), l.width, surfaceColor)
	if l.dividers {
		lines[l.resultsStart-1] = divider
		lines[l.height-2] = divider
	}

	switch {
	case len(m.results) > 0:
		for row := 0; row < l.rows && m.offset+row < len(m.results); row++ {
			i := m.offset + row
			lines[l.resultsStart+row] = m.renderResult(m.results[i], i == m.cursor, l.width)
		}
	case l.rows > 0 && m.query() != "":
		msg := fmt.Sprintf("  No matches for %q", truncate(m.query(), max(8, l.width-20)))
		lines[l.resultsStart] = fillLine(searchDimStyle.Render(msg), l.width, surfaceColor)
	case l.rows > 0:
		lines[l.resultsStart] = fillLine(searchDimStyle.Render("  Type to search across all libraries"), l.width, surfaceColor)
	}

	lines[l.height-1] = m.renderFooter(l)

	for i, line := range lines {
		lines[i] = ansi.Truncate(line, l.width, "…")
	}
	content := searchBgStyle.Width(l.width).Height(l.height).Render(strings.Join(lines, "\n"))
	return modalStyle.Render(content)
}

func (m *searchModal) renderHeader(width int) string {
	left := searchTitleStyle.Render("Global Search")
	var right string
	switch {
	case len(m.results) > 0:
		right = searchAccentBgStyle.Render(fmt.Sprintf("%d", m.cursor+1)) +
			searchDimStyle.Render(fmt.Sprintf(" / %d", len(m.results)))
	case m.query() != "":
		right = searchDimStyle.Render("0 matches")
	}
	return joinSides(left, right, width, surfaceColor)
}

func (m *searchModal) renderFooter(l searchLayout) string {
	var left string
	switch {
	case l.width >= 48:
		left = searchHintKeyStyle.Render("↑↓") + searchDimStyle.Render(" move  ") +
			searchHintKeyStyle.Render("Enter") + searchDimStyle.Render(" open  ") +
			searchHintKeyStyle.Render("Esc") + searchDimStyle.Render(" close")
	case l.width >= 24:
		left = searchHintKeyStyle.Render("↑↓") + searchDimStyle.Render(" ") +
			searchHintKeyStyle.Render("Enter") + searchDimStyle.Render(" ") +
			searchHintKeyStyle.Render("Esc")
	}

	var right string
	remaining := len(m.results) - (m.offset + l.rows)
	switch {
	case m.offset > 0 && remaining > 0:
		right = searchDimStyle.Render(fmt.Sprintf("↑ %d · ↓ %d", m.offset, remaining))
	case remaining > 0:
		right = searchDimStyle.Render(fmt.Sprintf("↓ %d more", remaining))
	case m.offset > 0:
		right = searchDimStyle.Render(fmt.Sprintf("↑ %d above", m.offset))
	}
	return joinSides(left, right, l.width, surfaceColor)
}

// highlightMatches renders text with matched rune positions highlighted.
func highlightMatches(text string, matchedIndexes []int, selected bool) string {
	normal, match := searchNormalStyle, searchMatchStyle
	if selected {
		normal, match = searchSelectedNormalStyle, searchSelectedMatchStyle
	}
	if len(matchedIndexes) == 0 {
		return normal.Render(text)
	}
	matchSet := make(map[int]bool, len(matchedIndexes))
	for _, idx := range matchedIndexes {
		matchSet[idx] = true
	}

	var result strings.Builder
	runes := []rune(text)
	for i := 0; i < len(runes); {
		isMatch := matchSet[i]
		start := i
		for i < len(runes) && matchSet[i] == isMatch {
			i++
		}
		seg := string(runes[start:i])
		if isMatch {
			result.WriteString(match.Render(seg))
		} else {
			result.WriteString(normal.Render(seg))
		}
	}
	return result.String()
}

func (m *searchModal) renderResult(result search.Result, selected bool, width int) string {
	bg := surfaceColor
	if selected {
		bg = highlightColor
	}

	var indicator string
	if selected {
		indicator = lipgloss.NewStyle().Foreground(accentColor).Background(bg).Render("▌ ")
	} else {
		indicator = lipgloss.NewStyle().Background(bg).Render("  ")
	}

	tagText, tagColor := "MOV ", mutedColor
	if result.Type == media.TypeShow {
		tagText, tagColor = "SHOW", infoColor
	} else if selected {
		tagColor = textColor
	}
	tag := lipgloss.NewStyle().Foreground(tagColor).Background(bg).Render(tagText) +
		lipgloss.NewStyle().Background(bg).Render("  ")

	prefix := indicator + tag
	prefixW := lipgloss.Width(prefix)

	year := resultYear(result.Item)
	yearStr := ""
	if year > 0 && width-prefixW-7 >= 12 {
		yearColor := mutedColor
		if selected {
			yearColor = textColor
		}
		yearStr = lipgloss.NewStyle().Foreground(yearColor).Background(bg).Render(fmt.Sprintf("%d", year)) +
			lipgloss.NewStyle().Background(bg).Render(" ")
	}
	yearW := lipgloss.Width(yearStr)

	title := strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(result.Title)
	titleBudget := max(1, width-prefixW-yearW-2)
	title = truncate(title, titleBudget)

	left := prefix + highlightMatches(title, result.MatchedIndexes, selected)
	if yearStr == "" {
		return fillLine(left, width, bg)
	}
	return joinSides(left, yearStr, width, bg)
}

func resultYear(item media.ListItem) int {
	switch v := item.(type) {
	case *media.Item:
		return v.Year
	case *media.Show:
		return v.Year
	default:
		return 0
	}
}

func fillLine(s string, width int, bg lipgloss.Color) string {
	padW := width - lipgloss.Width(s)
	if padW <= 0 {
		return s
	}
	return s + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", padW))
}

func joinSides(left, right string, width int, bg lipgloss.Color) string {
	if right == "" {
		return fillLine(left, width, bg)
	}
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		// Preserve left content when too narrow for both.
		return fillLine(left, width, bg)
	}
	return left + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", gap)) + right
}

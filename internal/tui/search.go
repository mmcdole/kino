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
	query := m.globalSearch.Query()
	if query == "" {
		m.globalSearch.SetResults(nil)
		return
	}
	m.globalSearch.SetResults(m.searchIndex.Search(query, m.libraries))
}

func (m *Model) navigateToSearchResult(item search.Entry) tea.Cmd {
	m.pendingSelect = nil
	m.cancelPendingModal()
	m.popTo(1)
	lib := m.findLibrary(item.LibraryID)
	if lib == nil {
		return m.notify(noticeError, "Library no longer available")
	}
	m.libraryColumn().SetSelectedByID(lib.ID)
	r := catalog.Library(*lib)
	m.pendingSelect = &pendingSelect{key: r.Key(), id: item.Item.GetID(), open: item.Type == media.TypeShow}
	return tea.Batch(m.pushColumn(r, lib.Name), m.trySelect(r.Key(), false))
}

// globalSearch is the command-palette style fuzzy search modal.
type globalSearch struct {
	resultsQuery string
	input        textinput.Model
	results      []search.Result
	cursor       int
	offset       int
	width        int
	height       int
	prevQuery    string
}

var (
	searchBlue = lipgloss.Color("#60A5FA")

	searchBgStyle             = lipgloss.NewStyle().Background(slateDark)
	searchTitleStyle          = lipgloss.NewStyle().Foreground(whiteColor).Bold(true).Background(slateDark)
	searchDimStyle            = lipgloss.NewStyle().Foreground(dimGray).Background(slateDark)
	searchHintKeyStyle        = lipgloss.NewStyle().Foreground(lightGray).Background(slateDark)
	searchAccentBgStyle       = lipgloss.NewStyle().Foreground(plexOrange).Background(slateDark)
	searchNormalStyle         = lipgloss.NewStyle().Foreground(lightGray).Background(slateDark)
	searchMatchStyle          = lipgloss.NewStyle().Foreground(plexOrange).Background(slateDark).Bold(true)
	searchSelectedNormalStyle = lipgloss.NewStyle().Foreground(whiteColor).Background(slateLight)
	searchSelectedMatchStyle  = lipgloss.NewStyle().Foreground(plexOrange).Background(slateLight).Bold(true)
)

// newGlobalSearch creates a new global search component.
func newGlobalSearch() globalSearch {
	ti := textinput.New()
	ti.Placeholder = "Search movies & shows..."
	ti.CharLimit = 100
	ti.Prompt = "❯ "
	ti.PromptStyle = lipgloss.NewStyle().Foreground(plexOrange).Bold(true).Background(slateDark)
	ti.TextStyle = lipgloss.NewStyle().Foreground(whiteColor).Background(slateDark)
	ti.PlaceholderStyle = searchDimStyle
	ti.Cursor.TextStyle = ti.TextStyle

	return globalSearch{
		input: ti,
	}
}

// Reset clears the query and results and focuses the input.
func (o *globalSearch) Reset() {
	o.resultsQuery = ""
	o.input.Focus()
	o.input.SetValue("")
	o.SetSize(o.width, o.height)
	o.results = nil
	o.cursor = 0
	o.offset = 0
	o.prevQuery = ""
}

// SetResults replaces the results, preserving selection when the same query is reindexed.
func (o *globalSearch) SetResults(results []search.Result) {
	var selected *search.Entry
	if o.resultsQuery == o.Query() && o.cursor < len(o.results) {
		selected = &o.results[o.cursor].Entry
	}
	o.results = results
	o.resultsQuery = o.Query()
	o.cursor = 0
	if selected != nil {
		for i, result := range results {
			if result.LibraryID == selected.LibraryID && result.Type == selected.Type && result.Item.GetID() == selected.Item.GetID() {
				o.cursor = i
				break
			}
		}
	} else {
		o.offset = 0
	}
	o.ensureVisible(o.layout().rows)
}

// SetSize fits the input and result viewport to the terminal.
func (o *globalSearch) SetSize(width, height int) {
	o.width = max(0, width)
	o.height = max(0, height)
	layout := o.layout()
	o.input.Width = max(1, layout.width-lipgloss.Width(o.input.Prompt)-1)
	o.input.SetCursor(o.input.Position())
	o.ensureVisible(layout.rows)
}

// Query returns the current search query.
func (o globalSearch) Query() string {
	return o.input.Value()
}

// QueryChanged returns true if the query changed since last check and updates prevQuery.
func (o *globalSearch) QueryChanged() bool {
	current := o.input.Value()
	if current != o.prevQuery {
		o.prevQuery = current
		return true
	}
	return false
}

// Selected returns the selected result's Entry.
func (o globalSearch) Selected() *search.Entry {
	if len(o.results) == 0 || o.cursor >= len(o.results) {
		return nil
	}
	return &o.results[o.cursor].Entry
}

// ResultCount returns the number of results.
func (o globalSearch) ResultCount() int {
	return len(o.results)
}

// Init initializes the component.
func (o globalSearch) Init() tea.Cmd {
	return textinput.Blink
}

// Update handles messages. outcomeSubmit means a result was chosen.
func (o globalSearch) Update(msg tea.Msg) (globalSearch, tea.Cmd, outcome) {
	var cmd tea.Cmd
	resultCount := o.ResultCount()

	if keyMsg, ok := msg.(tea.KeyMsg); ok {
		switch keyMsg.String() {
		case "esc":
			o.input.Blur()
			return o, nil, outcomeCancel

		case "enter":
			if o.Selected() != nil {
				return o, nil, outcomeSubmit
			}
			return o, nil, outcomeContinue

		case "down", "ctrl+n":
			if o.cursor < resultCount-1 {
				o.cursor++
				o.ensureVisible(o.layout().rows)
			}
			return o, nil, outcomeContinue

		case "up", "ctrl+p":
			if o.cursor > 0 {
				o.cursor--
				o.ensureVisible(o.layout().rows)
			}
			return o, nil, outcomeContinue

		case "pgdown":
			if resultCount > 0 {
				rows := max(1, o.layout().rows)
				o.cursor = min(resultCount-1, o.cursor+rows)
				o.ensureVisible(rows)
			}
			return o, nil, outcomeContinue

		case "pgup":
			if resultCount > 0 {
				rows := max(1, o.layout().rows)
				o.cursor = max(0, o.cursor-rows)
				o.ensureVisible(rows)
			}
			return o, nil, outcomeContinue
		}
	}

	o.input, cmd = o.input.Update(msg)
	return o, cmd, outcomeContinue
}

func (o *globalSearch) ensureVisible(maxVisible int) {
	maxVisible = max(1, maxVisible)
	o.offset = min(o.offset, max(0, len(o.results)-maxVisible))
	if o.cursor < o.offset {
		o.offset = o.cursor
	}
	if o.cursor >= o.offset+maxVisible {
		o.offset = o.cursor - maxVisible + 1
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
func (o globalSearch) layout() searchLayout {
	frameWidth, frameHeight := modalStyle.GetFrameSize()
	width := min(76, max(44, o.width*2/3), max(0, o.width-4))
	height := min(23, max(0, o.height-2))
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

// View renders the modal; its parent owns placement on the screen.
func (o globalSearch) View() string {
	if o.width == 0 || o.height == 0 {
		return ""
	}
	if o.width < 12 || o.height < 9 {
		return ansi.Truncate("Global Search", o.width, "")
	}
	l := o.layout()
	blank := searchBgStyle.Render(strings.Repeat(" ", l.width))
	divider := searchDimStyle.Render(strings.Repeat("─", l.width))

	lines := make([]string, l.height)
	for i := range lines {
		lines[i] = blank
	}

	lines[0] = o.renderHeader(l.width)
	lines[l.inputRow] = fillLine(o.input.View(), l.width, slateDark)
	if l.dividers {
		lines[l.resultsStart-1] = divider
		lines[l.height-2] = divider
	}

	switch {
	case len(o.results) > 0:
		for row := 0; row < l.rows && o.offset+row < len(o.results); row++ {
			i := o.offset + row
			lines[l.resultsStart+row] = o.renderResult(o.results[i], i == o.cursor, l.width)
		}
	case l.rows > 0 && o.Query() != "":
		msg := fmt.Sprintf("  No matches for %q", truncate(o.Query(), max(8, l.width-20)))
		lines[l.resultsStart] = fillLine(searchDimStyle.Render(msg), l.width, slateDark)
	case l.rows > 0:
		lines[l.resultsStart] = fillLine(searchDimStyle.Render("  Type to search across all libraries"), l.width, slateDark)
	}

	lines[l.height-1] = o.renderFooter(l)

	for i, line := range lines {
		lines[i] = ansi.Truncate(line, l.width, "…")
	}
	content := searchBgStyle.Width(l.width).Height(l.height).Render(strings.Join(lines, "\n"))
	return modalStyle.Render(content)
}

func (o globalSearch) renderHeader(width int) string {
	left := searchTitleStyle.Render("Global Search")
	var right string
	switch {
	case len(o.results) > 0:
		right = searchAccentBgStyle.Render(fmt.Sprintf("%d", o.cursor+1)) +
			searchDimStyle.Render(fmt.Sprintf(" / %d", len(o.results)))
	case o.Query() != "":
		right = searchDimStyle.Render("0 matches")
	}
	return joinSides(left, right, width, slateDark)
}

func (o globalSearch) renderFooter(l searchLayout) string {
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
	remaining := len(o.results) - (o.offset + l.rows)
	switch {
	case o.offset > 0 && remaining > 0:
		right = searchDimStyle.Render(fmt.Sprintf("↑ %d · ↓ %d", o.offset, remaining))
	case remaining > 0:
		right = searchDimStyle.Render(fmt.Sprintf("↓ %d more", remaining))
	case o.offset > 0:
		right = searchDimStyle.Render(fmt.Sprintf("↑ %d above", o.offset))
	}
	return joinSides(left, right, l.width, slateDark)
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

func (o globalSearch) renderResult(result search.Result, selected bool, width int) string {
	bg := slateDark
	if selected {
		bg = slateLight
	}

	var indicator string
	if selected {
		indicator = lipgloss.NewStyle().Foreground(plexOrange).Background(bg).Render("▌ ")
	} else {
		indicator = lipgloss.NewStyle().Background(bg).Render("  ")
	}

	tagText, tagColor := "MOV ", dimGray
	if result.Type == media.TypeShow {
		tagText, tagColor = "SHOW", searchBlue
	} else if selected {
		tagColor = lightGray
	}
	tag := lipgloss.NewStyle().Foreground(tagColor).Background(bg).Render(tagText) +
		lipgloss.NewStyle().Background(bg).Render("  ")

	prefix := indicator + tag
	prefixW := lipgloss.Width(prefix)

	year := resultYear(result.Item)
	yearStr := ""
	if year > 0 && width-prefixW-7 >= 12 {
		yearColor := dimGray
		if selected {
			yearColor = lightGray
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

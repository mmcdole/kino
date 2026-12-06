package components

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
	"github.com/mmcdole/kino/internal/tui/styles"
)

// GlobalSearch is the fuzzy search modal component
type GlobalSearch struct {
	resultsQuery string
	input        textinput.Model
	results      []search.Result
	cursor       int
	offset       int
	width        int
	height       int
	prevQuery    string
}

// NewGlobalSearch creates a new global search component
func NewGlobalSearch() GlobalSearch {
	ti := textinput.New()
	ti.Placeholder = "Search..."
	ti.CharLimit = 100
	ti.Width = 40
	ti.Prompt = "/ "
	ti.PromptStyle = styles.AccentStyle
	ti.TextStyle = lipgloss.NewStyle().Foreground(styles.White)
	ti.PlaceholderStyle = styles.DimStyle

	return GlobalSearch{
		input: ti,
	}
}

// Reset clears the query and results and focuses the input.
func (o *GlobalSearch) Reset() {
	o.resultsQuery = ""
	o.input.Focus()
	o.input.SetValue("")
	o.input.Placeholder = "Type to search..."
	o.input.Prompt = "🔍 "
	o.SetSize(o.width, o.height)
	o.results = nil
	o.cursor = 0
	o.offset = 0
	o.prevQuery = ""
}

// SetResults replaces the results, preserving selection when the same query is reindexed.
func (o *GlobalSearch) SetResults(results []search.Result) {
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
func (o *GlobalSearch) SetSize(width, height int) {
	o.width = max(0, width)
	o.height = max(0, height)
	layout := o.layout()
	o.input.Width = max(1, layout.width-lipgloss.Width(o.input.Prompt)-1)
	o.input.SetCursor(o.input.Position())
	o.ensureVisible(layout.rows)
}

// Query returns the current search query
func (o GlobalSearch) Query() string {
	return o.input.Value()
}

// QueryChanged returns true if the query changed since last check and updates prevQuery
func (o *GlobalSearch) QueryChanged() bool {
	current := o.input.Value()
	if current != o.prevQuery {
		o.prevQuery = current
		return true
	}
	return false
}

// Selected returns the selected result's Entry
func (o GlobalSearch) Selected() *search.Entry {
	if len(o.results) == 0 || o.cursor >= len(o.results) {
		return nil
	}
	return &o.results[o.cursor].Entry
}

// ResultCount returns the number of results
func (o GlobalSearch) ResultCount() int {
	return len(o.results)
}

// Init initializes the component
func (o GlobalSearch) Init() tea.Cmd {
	return textinput.Blink
}

// Update handles messages. Submit means a result was chosen.
func (o GlobalSearch) Update(msg tea.Msg) (GlobalSearch, tea.Cmd, Outcome) {
	var cmd tea.Cmd
	resultCount := o.ResultCount()

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch {
		case key.Matches(msg, GlobalSearchKeys.Escape):
			o.input.Blur()
			return o, nil, Cancel

		case key.Matches(msg, GlobalSearchKeys.Enter):
			if o.Selected() != nil {
				return o, nil, Submit
			}
			return o, nil, Continue

		case key.Matches(msg, GlobalSearchKeys.Down):
			if o.cursor < resultCount-1 {
				o.cursor++
				o.ensureVisible(o.layout().rows)
			}
			return o, nil, Continue

		case key.Matches(msg, GlobalSearchKeys.Up):
			if o.cursor > 0 {
				o.cursor--
				o.ensureVisible(o.layout().rows)
			}
			return o, nil, Continue

		default:
			// Pass to text input
			o.input, cmd = o.input.Update(msg)
			return o, cmd, Continue
		}
	}

	// Handle other messages
	o.input, cmd = o.input.Update(msg)
	return o, cmd, Continue
}

func (o *GlobalSearch) ensureVisible(maxVisible int) {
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
	header, rows  int
}

// Geometry depends on terminal size so query and result changes cannot move the modal.
func (o GlobalSearch) layout() searchLayout {
	frameWidth, frameHeight := styles.ModalStyle.GetFrameSize()
	width := min(80, max(40, o.width*2/3), max(0, o.width-4))
	height := min(19, max(0, o.height-2))
	layout := searchLayout{width: max(1, width-frameWidth), height: max(1, height-frameHeight), header: 4}
	if layout.height < 7 {
		layout.header = 2
	}
	layout.rows = max(0, layout.height-layout.header-1)
	return layout
}

// View renders the modal; its parent owns placement on the screen.
func (o GlobalSearch) View() string {
	if o.width == 0 || o.height == 0 {
		return ""
	}
	if o.width < 12 || o.height < 9 {
		return ansi.Truncate("Global Search", o.width, "")
	}
	layout := o.layout()
	lines := make([]string, layout.height)
	lines[0] = "Global Search"
	lines[layout.header/2] = o.input.View()
	for row := 0; row < layout.rows && o.offset+row < len(o.results); row++ {
		i := o.offset + row
		lines[layout.header+row] = o.renderResult(o.results[i], i == o.cursor, layout.width)
	}
	if len(o.results) == 0 && o.Query() != "" && layout.rows > 0 {
		lines[layout.header] = styles.DimStyle.Render("No matches found")
	}
	if remaining := len(o.results) - (o.offset + layout.rows); remaining > 0 {
		lines[len(lines)-1] = styles.DimStyle.Render(fmt.Sprintf("... and %d more", remaining))
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, layout.width, "…")
	}
	content := lipgloss.NewStyle().Width(layout.width).Height(layout.height).Render(strings.Join(lines, "\n"))
	return styles.ModalStyle.Render(content)
}

var (
	searchNormalStyle         = lipgloss.NewStyle().Foreground(styles.LightGray)
	searchMatchStyle          = lipgloss.NewStyle().Foreground(styles.PlexOrange).Bold(true)
	searchSelectedNormalStyle = lipgloss.NewStyle().Foreground(styles.White).Background(styles.SlateLight)
	searchSelectedMatchStyle  = lipgloss.NewStyle().Foreground(styles.PlexOrange).Background(styles.SlateLight).Bold(true)
)

// highlightMatches renders text with matched characters highlighted.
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

func (o GlobalSearch) renderResult(result search.Result, selected bool, width int) string {
	badge := "MOV"
	if result.Type == media.TypeShow {
		badge = "SHOW"
	}
	prefix := styles.DimBadgeStyle.Render(badge) + " "
	title := result.Title
	if item, ok := result.Item.(*media.Item); ok && result.Type == media.TypeMovie && item.Year > 0 {
		title = fmt.Sprintf("%s (%d)", item.Title, item.Year)
	}
	title = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(title)
	title = styles.Truncate(title, max(1, width-lipgloss.Width(prefix)-2))
	return prefix + highlightMatches(title, result.MatchedIndexes, selected)
}

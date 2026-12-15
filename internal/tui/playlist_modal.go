package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// playlistChange represents a pending change to playlist membership.
type playlistChange struct {
	PlaylistID string
	Add        bool // true = add to playlist, false = remove from playlist
}

type playlistRow struct {
	playlist *media.Playlist
	original bool
	checked  bool
}

// playlistModal is a modal for managing playlist membership.
type playlistModal struct {
	loading bool
	item    media.ListItem
	rows    []playlistRow

	cursor     int
	createMode bool
	newTitle   textinput.Model

	width int
}

func newPlaylistModal() playlistModal {
	ti := textinput.New()
	ti.Placeholder = "Playlist name..."
	ti.Prompt = "> "
	ti.PromptStyle = theme.surfaceAccent
	ti.TextStyle = theme.surfaceText
	ti.PlaceholderStyle = theme.surfaceDim
	ti.CharLimit = 50
	ti.Width = 33

	return playlistModal{newTitle: ti}
}

func (m *playlistModal) open(memberships []catalog.PlaylistMembership, item media.ListItem) {
	m.loading = false
	m.item = item
	m.rows = make([]playlistRow, len(memberships))
	for i, member := range memberships {
		m.rows[i] = playlistRow{playlist: member.Playlist, original: member.Contains, checked: member.Contains}
	}
	m.cursor = 0
	m.createMode = false
	m.newTitle.SetValue("")
	m.newTitle.Blur()
}

func (m *playlistModal) beginLoading(item media.ListItem) {
	m.open(nil, item)
	m.loading = true
}

func (m *playlistModal) setWidth(width int) {
	m.width = width
	modalWidth := 40
	if width > 0 && width < 60 {
		modalWidth = width - 10
	}
	m.newTitle.Width = max(1, modalWidth-7)
}

// changes returns the added/removed playlist changes to apply.
func (m *playlistModal) changes() []playlistChange {
	var out []playlistChange
	for _, row := range m.rows {
		if row.checked != row.original {
			out = append(out, playlistChange{PlaylistID: row.playlist.ID, Add: row.checked})
		}
	}
	return out
}

// update handles messages. outcomeSubmit applies the checkbox changes;
// create reports that a new playlist was named.
func (m *playlistModal) update(msg tea.Msg) (tea.Cmd, outcome, bool) {
	if m.createMode {
		if keyMsg, ok := msg.(tea.KeyMsg); ok {
			switch keyMsg.String() {
			case "esc":
				m.createMode = false
				m.newTitle.Blur()
				m.newTitle.SetValue("")
				return nil, outcomeContinue, false
			case "enter":
				if m.newTitle.Value() != "" {
					m.createMode = false
					m.newTitle.Blur()
					return nil, outcomeSubmit, true
				}
				return nil, outcomeContinue, false
			}
		}
		var cmd tea.Cmd
		m.newTitle, cmd = m.newTitle.Update(msg)
		return cmd, outcomeContinue, false
	}

	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil, outcomeContinue, false
	}

	switch keyMsg.String() {
	case "j", "down":
		// +1 for the "Create new" option at the end.
		if m.cursor < len(m.rows) {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case " ", "enter":
		if m.cursor < len(m.rows) {
			row := &m.rows[m.cursor]
			row.checked = !row.checked
		} else {
			m.createMode = true
			return m.newTitle.Focus(), outcomeContinue, false
		}
	case "n":
		m.createMode = true
		return m.newTitle.Focus(), outcomeContinue, false
	case "esc", "q":
		return nil, outcomeSubmit, false
	}
	return nil, outcomeContinue, false
}

// view renders the playlist modal; its parent owns screen placement.
func (m *playlistModal) view() string {
	if m.loading {
		return theme.modalStyle.Render("Loading playlists…\n\nEsc: Cancel")
	}
	modalWidth := 40
	if m.width > 0 && m.width < 60 {
		modalWidth = m.width - 10
	}

	var lines []string

	// Title: show which item the checkboxes affect — the modal opens async,
	// so the cursor may have moved since it was requested.
	title := "Manage Playlists"
	if m.item != nil {
		title = "Add to Playlist: " + truncate(m.item.GetTitle(), 25)
	}
	lines = append(lines, theme.modalTitleStyle.Render(title), "")

	rowWidth := modalWidth - 4
	for i, row := range m.rows {
		checkbox := "[ ]"
		if row.checked {
			checkbox = "[x]"
		}
		line := renderModalRow(checkbox+" "+row.playlist.Title, rowWidth, i == m.cursor, row.checked)
		lines = append(lines, "  "+line)
	}

	var createLine string
	switch {
	case m.createMode:
		createLine = ansi.Truncate(m.newTitle.View(), rowWidth, "")
	case m.cursor == len(m.rows):
		createLine = renderModalRow("[+] Create new playlist...", rowWidth, true, false)
	default:
		createLine = theme.dimStyle.Render(pad("[+] Create new playlist...", rowWidth))
	}
	lines = append(lines, "", "  "+createLine, "", theme.dimStyle.Render("Space: Toggle  n: New  Esc: Done"))

	return theme.modalStyle.Width(modalWidth).Render(strings.Join(lines, "\n"))
}

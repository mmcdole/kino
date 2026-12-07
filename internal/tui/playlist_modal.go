package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

// playlistChange represents a pending change to playlist membership.
type playlistChange struct {
	PlaylistID string
	Add        bool // true = add to playlist, false = remove from playlist
}

// playlistModal is a modal for managing playlist membership.
type playlistModal struct {
	loading    bool
	item       media.ListItem
	playlists  []*media.Playlist
	membership map[string]bool // Current membership: playlist ID -> is member
	pending    map[string]bool // Toggled state: playlist ID -> should be member

	cursor     int
	createMode bool
	newTitle   textinput.Model

	width int
}

func newPlaylistModal() playlistModal {
	ti := textinput.New()
	ti.Placeholder = "Playlist name..."
	ti.Prompt = "> "
	ti.CharLimit = 50
	ti.Width = 33

	return playlistModal{
		membership: make(map[string]bool),
		pending:    make(map[string]bool),
		newTitle:   ti,
	}
}

// open displays the modal with the given playlists and item.
func (m *playlistModal) open(playlists []*media.Playlist, membership map[string]bool, item media.ListItem) {
	m.loading = false
	m.playlists = playlists
	m.item = item
	m.membership = membership
	m.cursor = 0
	m.createMode = false
	m.newTitle.SetValue("")
	m.newTitle.Blur()

	m.pending = make(map[string]bool, len(membership))
	for id, isMember := range membership {
		m.pending[id] = isMember
	}
}

func (m *playlistModal) beginLoading(item media.ListItem) {
	m.open(nil, nil, item)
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
	for id, shouldBeMember := range m.pending {
		if shouldBeMember != m.membership[id] {
			out = append(out, playlistChange{
				PlaylistID: id,
				Add:        shouldBeMember,
			})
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
		if m.cursor < len(m.playlists) {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case " ", "enter":
		if m.cursor < len(m.playlists) {
			playlist := m.playlists[m.cursor]
			m.pending[playlist.ID] = !m.pending[playlist.ID]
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
		return modalStyle.Render("Loading playlists…\n\nEsc: Cancel")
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
	lines = append(lines, modalTitleStyle.Render(title), "")

	rowWidth := modalWidth - 4
	for i, playlist := range m.playlists {
		isMember := m.pending[playlist.ID]
		checkbox := "[ ]"
		if isMember {
			checkbox = "[x]"
		}
		line := renderModalRow(checkbox+" "+playlist.Title, rowWidth, i == m.cursor, isMember)
		lines = append(lines, "  "+line)
	}

	var createLine string
	switch {
	case m.createMode:
		createLine = ansi.Truncate(m.newTitle.View(), rowWidth, "")
	case m.cursor == len(m.playlists):
		createLine = renderModalRow("[+] Create new playlist...", rowWidth, true, false)
	default:
		createLine = dimStyle.Render(pad("[+] Create new playlist...", rowWidth))
	}
	lines = append(lines, "", "  "+createLine, "", dimStyle.Render("Space: Toggle  n: New  Esc: Done"))

	return modalStyle.Width(modalWidth).Render(strings.Join(lines, "\n"))
}

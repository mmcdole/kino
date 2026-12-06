package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

// playlistChange represents a pending change to playlist membership
type playlistChange struct {
	PlaylistID string
	Add        bool // true = add to playlist, false = remove from playlist
}

// playlistModal is a modal for managing playlist membership
type playlistModal struct {
	loading    bool
	item       *media.Item
	playlists  []*media.Playlist
	membership map[string]bool // Current membership: playlist ID -> is member
	pending    map[string]bool // Toggled state: playlist ID -> should be member

	cursor     int
	createMode bool
	newTitle   textinput.Model

	width int
}

// newPlaylistModal creates a new playlist modal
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

// Show displays the modal with the given playlists and item
func (m *playlistModal) Show(playlists []*media.Playlist, membership map[string]bool, item *media.Item) {
	m.loading = false
	m.playlists = playlists
	m.item = item
	m.membership = membership
	m.cursor = 0
	m.createMode = false
	m.newTitle.SetValue("")
	m.newTitle.Blur()

	// Initialize pending with current membership
	m.pending = make(map[string]bool)
	for id, isMember := range membership {
		m.pending[id] = isMember
	}
}

func (m *playlistModal) BeginLoading(item *media.Item) {
	m.Show(nil, nil, item)
	m.loading = true
}
func (m playlistModal) IsLoading() bool { return m.loading }

// Item returns the media item being managed
func (m *playlistModal) Item() *media.Item {
	return m.item
}

// NewPlaylistTitle returns the title entered for new playlist creation
func (m *playlistModal) NewPlaylistTitle() string {
	return m.newTitle.Value()
}

// SetWidth sets the available width for the modal.
func (m *playlistModal) SetWidth(width int) {
	m.width = width
	modalWidth := 40
	if width > 0 && width < 60 {
		modalWidth = width - 10
	}
	m.newTitle.Width = max(1, modalWidth-7)
}

// GetChanges returns the list of changes to apply (added/removed playlists)
func (m *playlistModal) GetChanges() []playlistChange {
	var changes []playlistChange
	for id, shouldBeMember := range m.pending {
		wasMember := m.membership[id]
		if shouldBeMember != wasMember {
			changes = append(changes, playlistChange{
				PlaylistID: id,
				Add:        shouldBeMember,
			})
		}
	}
	return changes
}

// HandleKeyMsg processes a key message. outcomeSubmit applies the checkbox changes;
// create reports that a new playlist was named.
func (m *playlistModal) HandleKeyMsg(msg tea.KeyMsg) (outcome outcome, create bool) {
	// Handle create mode (text input active)
	if m.createMode {
		switch msg.String() {
		case "esc":
			m.createMode = false
			m.newTitle.Blur()
			m.newTitle.SetValue("")
			return outcomeContinue, false
		case "enter":
			if m.newTitle.Value() != "" {
				m.createMode = false
				m.newTitle.Blur()
				return outcomeSubmit, true
			}
			return outcomeContinue, false
		default:
			m.newTitle, _ = m.newTitle.Update(msg)
			return outcomeContinue, false
		}
	}

	// Normal navigation mode
	switch msg.String() {
	case "j", "down":
		// +1 for the "Create new" option at the end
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
			m.newTitle.Focus()
		}
	case "n":
		m.createMode = true
		m.newTitle.Focus()
	case "esc", "q":
		return outcomeSubmit, false
	}
	return outcomeContinue, false
}

// View renders the playlist modal; its parent owns screen placement.
func (m *playlistModal) View() string {
	if m.loading {
		return modalStyle.Render("Loading playlists…\n\nEsc: Cancel")
	}
	// Modal width
	modalWidth := 40
	if m.width > 0 && m.width < 60 {
		modalWidth = m.width - 10
	}

	var lines []string

	// Title: show which item the checkboxes affect — the modal opens async,
	// so the cursor may have moved since it was requested
	title := "Manage Playlists"
	if m.item != nil {
		title = "Add to Playlist: " + truncate(m.item.Title, 25)
	}
	lines = append(lines, modalTitleStyle.Render(title), "")

	// Playlist items with checkboxes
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

	// "Create new playlist" option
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

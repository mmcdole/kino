package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
)

// handleKeyMsg handles keyboard input.
func (m *Model) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	// Ctrl+C always quits, even inside modals and text inputs.
	if msg.String() == "ctrl+c" {
		m.requests.cancel()
		return tea.Quit
	}

	switch m.overlay {
	case overlayHelp:
		// Any key returns to browsing, as the help screen promises.
		m.overlay = overlayNone
		return nil
	case overlayConfirmLogout:
		switch msg.String() {
		case "y", "Y":
			m.loggingOut = true
			return logoutCmd(m.opts.Logout)
		case "n", "N", "esc":
			m.overlay = overlayNone
		}
		return nil
	case overlayConfirmDelete:
		playlist := m.confirmDelete
		switch msg.String() {
		case "y", "Y":
			m.overlay, m.confirmDelete = overlayNone, nil
			return m.beginDeletePlaylist(playlist.ID)
		case "n", "N", "esc":
			m.overlay, m.confirmDelete = overlayNone, nil
		}
		return nil
	case overlaySearch:
		return m.handleSearchInput(msg)
	case overlaySort:
		return m.handleSortModalInput(msg)
	case overlayPlaylists:
		return m.handlePlaylistModalInput(msg)
	case overlayInput:
		return m.handleInputModalInput(msg)
	}
	if top := m.topColumn(); top != nil && top.isFilterTyping() {
		top.update(msg)
		return nil
	}

	// Global keys.
	switch msg.String() {
	case "q":
		m.requests.cancel()
		return tea.Quit
	case "?":
		m.overlay = overlayHelp
		return nil
	case "esc":
		return m.handleEscape()
	case "/":
		if top := m.topColumn(); top != nil {
			top.toggleFilter()
		}
		return nil
	case "f":
		return m.openSearch()
	case "s":
		return m.handleSort()
	case "h", "left", "backspace":
		return m.handleBack()
	case "l", "right", "enter":
		return m.handleOpen()
	case "r":
		return m.handleRefresh()
	case "R":
		return m.handleRefreshAll()
	case "w":
		return m.handleSetWatched(true)
	case "u":
		return m.handleSetWatched(false)
	case "p":
		return m.handlePlay()
	case "i":
		m.showInspector = !m.showInspector
		m.updateLayout()
		return nil
	case "L":
		m.overlay = overlayConfirmLogout
		return nil
	case " ":
		return m.handlePlaylistModal()
	case "x":
		return m.handleDelete()
	case "n":
		return m.handleNewPlaylist()
	}

	// Let the focused column handle remaining keys (j/k/g/G navigation).
	if top := m.topColumn(); top != nil {
		return top.update(msg)
	}

	return nil
}

// ----------------------------------------------------------------------------
// Global key handlers
// ----------------------------------------------------------------------------

// handleEscape clears active filter or cancels a pending search selection.
func (m *Model) handleEscape() tea.Cmd {
	if top := m.topColumn(); top != nil && top.filterActive {
		top.clearFilter()
		return nil
	}
	if m.pendingSelect != nil {
		m.pendingSelect = nil
		return m.notify(noticeInfo, "Navigation cancelled")
	}
	// Esc dismisses a persistent alert once the user has read it.
	if m.notice.Kind == noticeAlert && m.notice.Text != "" {
		m.clearNotice()
		return nil
	}
	return nil
}

func (m *Model) openSearch() tea.Cmd {
	cmd := m.searchModal.reset()
	m.searchModal.setSize(m.width, m.height)
	m.overlay = overlaySearch
	return cmd
}

// handleOpen drills into a container or plays/resumes the selected item (l/→/Enter).
func (m *Model) handleOpen() tea.Cmd {
	// Manual navigation cancels any pending search selection; a stale
	// selection resuming on a later load would teleport the user.
	m.pendingSelect = nil
	top := m.topColumn()
	if top == nil {
		return nil
	}
	if top.canDrillInto() {
		return m.drillSelected()
	}
	if item := top.selectedMediaItem(); item != nil {
		var at time.Duration
		if item.ShouldResume() {
			at = item.ViewOffset
		}
		return m.beginPlayback(*item, at)
	}
	return nil
}

// handleSort opens the sort modal for movies/shows columns.
func (m *Model) handleSort() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	opts := top.opts.SortFields
	if opts == nil {
		return m.notAvailableHere("Sort (s)")
	}
	m.sortModal.open(opts, top.list.sortField, top.list.sortDir)
	m.overlay = overlaySort
	return nil
}

// handleRefresh uses the same collection path as browsing, preserving visible data.
func (m *Model) handleRefresh() tea.Cmd {
	col, ok := m.topCollection()
	if !ok {
		return nil
	}
	if col.Kind == catalog.KindLibraries {
		lib := m.topColumn().selectedLibrary()
		if lib == nil {
			return m.loadCollection(col, catalog.Refresh, false)
		}
		if lib.ID == playlistsLibraryID {
			col = catalog.Playlists()
		} else {
			col = catalog.Library(*lib)
		}
		return m.loadCollection(col, catalog.Refresh, true)
	}
	return m.loadCollection(col, catalog.Refresh, false)
}

func (m *Model) handleRefreshAll() tea.Cmd {
	m.pendingSelect = nil
	cmds := []tea.Cmd{
		m.loadCollection(catalog.Libraries(), catalog.Refresh, false),
		m.syncLibraries(catalog.Refresh),
	}
	for _, c := range m.columns[1:] {
		col := c.collection
		if col.Kind == catalog.KindSeasons || col.Kind == catalog.KindEpisodes || col.Kind == catalog.KindPlaylistItems {
			cmds = append(cmds, m.loadCollection(col, catalog.Refresh, false))
		}
	}
	return tea.Batch(cmds...)
}

// handleSetWatched marks the selected item watched or unwatched.
func (m *Model) handleSetWatched(played bool) tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	item := top.selectedMediaItem()
	if item == nil {
		if played {
			return m.notAvailableHere("Mark watched (w)")
		}
		return m.notAvailableHere("Mark unwatched (u)")
	}
	col, _ := m.topCollection()
	return m.beginSetWatched(*item, col.LibraryID, played)
}

// handlePlay plays the selected item from the beginning.
func (m *Model) handlePlay() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	item := top.selectedMediaItem()
	if item == nil {
		return m.notAvailableHere("Play (p)")
	}
	return m.beginPlayback(*item, 0)
}

// notAvailableHere emits a short status explaining that a key does nothing
// for the current selection, instead of silently ignoring it.
func (m *Model) notAvailableHere(action string) tea.Cmd {
	return m.notify(noticeInfo, action+" is not available for this item")
}

// handlePlaylistModal opens the playlist modal for the selected item.
func (m *Model) handlePlaylistModal() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	if !m.opts.HasPlaylists {
		return m.notify(noticeInfo, "This server has no playlists")
	}
	item := top.selectedMediaItem()
	if item == nil {
		return m.notAvailableHere("Playlists (space)")
	}
	m.playlistModal.beginLoading(item)
	m.playlistModal.setWidth(m.width)
	m.overlay = overlayPlaylists
	req := m.requests.begin("playlist-modal")
	return checkPlaylistsCmd(m.catalog, req, *item)
}

// handleDelete handles deletion of playlists or playlist items.
func (m *Model) handleDelete() tea.Cmd {
	top := m.topColumn()
	col, ok := m.topCollection()
	if top == nil || !ok {
		return nil
	}
	switch col.Kind {
	case catalog.KindPlaylistItems:
		if item := top.selectedMediaItem(); item != nil {
			return m.beginRemoveFromPlaylist(col.ID, item.ID)
		}
	case catalog.KindPlaylists:
		// Deleting a playlist is irreversible and server-side: confirm first.
		if playlist := top.selectedPlaylist(); playlist != nil {
			m.overlay, m.confirmDelete = overlayConfirmDelete, playlist
			return nil
		}
	default:
		return m.notify(noticeInfo, "Remove (x) only works in playlists")
	}
	return nil
}

// handleNewPlaylist opens the new-playlist name input (playlists column only).
func (m *Model) handleNewPlaylist() tea.Cmd {
	if col, ok := m.topCollection(); !ok || col.Kind != catalog.KindPlaylists {
		return nil
	}
	m.overlay = overlayInput
	return m.inputModal.open("New Playlist")
}

// ----------------------------------------------------------------------------
// Modal input handlers
// ----------------------------------------------------------------------------

func (m *Model) handleSearchInput(msg tea.KeyMsg) tea.Cmd {
	cmd, res := m.searchModal.update(msg)
	switch res {
	case outcomeCancel:
		m.overlay = overlayNone
	case outcomeSubmit:
		result := m.searchModal.selected()
		m.overlay = overlayNone
		return tea.Batch(cmd, m.navigateToSearchResult(*result))
	default:
		if m.searchModal.query() != m.searchModal.resultsQuery {
			m.refreshSearch()
		}
	}
	return cmd
}

func (m *Model) handleSortModalInput(msg tea.KeyMsg) tea.Cmd {
	res, selection := m.sortModal.update(msg)
	if res == outcomeSubmit {
		if top := m.topColumn(); top != nil {
			top.applySort(selection.Field, selection.Direction)
		}
	}
	if res != outcomeContinue {
		m.overlay = overlayNone
	}
	return nil
}

// handlePlaylistModalInput handles input while the playlist modal is open.
// Closing the modal applies its checkbox changes.
func (m *Model) handlePlaylistModalInput(msg tea.KeyMsg) tea.Cmd {
	if m.playlistModal.loading {
		if msg.String() == "esc" {
			m.cancelPendingModal()
		}
		return nil
	}
	cmd, res, create := m.playlistModal.update(msg)
	if res != outcomeSubmit {
		return cmd
	}
	m.overlay = overlayNone
	return tea.Batch(cmd, m.applyPlaylistModal(create))
}

func (m *Model) applyPlaylistModal(create bool) tea.Cmd {
	item := m.playlistModal.item
	if item == nil {
		return nil
	}
	var cmds []tea.Cmd
	if create {
		title := m.playlistModal.newTitle.Value()
		if title == "" {
			return nil
		}
		cmds = append(cmds, m.beginCreatePlaylist(title, item.ID))
	}
	for _, change := range m.playlistModal.changes() {
		if change.Add {
			cmds = append(cmds, m.beginAddToPlaylist(change.PlaylistID, item.ID))
		} else {
			cmds = append(cmds, m.beginRemoveFromPlaylist(change.PlaylistID, item.ID))
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) handleInputModalInput(msg tea.KeyMsg) tea.Cmd {
	cmd, res := m.inputModal.update(msg)
	switch res {
	case outcomeSubmit:
		m.overlay = overlayNone
		if title := m.inputModal.value(); title != "" {
			return m.beginCreatePlaylist(title, "")
		}
		return nil
	case outcomeCancel:
		m.overlay = overlayNone
		return nil
	}
	return cmd
}

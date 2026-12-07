package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

func (m *Model) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	// Ctrl+C always quits, even inside modals and text inputs.
	if msg.String() == "ctrl+c" {
		m.cancel()
		return tea.Quit
	}

	switch m.overlay {
	case overlayHelp:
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
		return top.update(msg)
	}

	switch msg.String() {
	case "q":
		m.cancel()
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

	if top := m.topColumn(); top != nil {
		return top.update(msg)
	}
	return nil
}

func (m *Model) handleEscape() tea.Cmd {
	if top := m.topColumn(); top != nil && top.filterActive {
		top.clearFilter()
		return nil
	}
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

func (m *Model) handleOpen() tea.Cmd {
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

func (m *Model) handleSort() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	opts := top.opts.SortFields
	if opts == nil {
		return m.notAvailableHere("Sort (s)")
	}
	m.sortModal.open(opts, top.sortField, top.sortDir)
	m.overlay = overlaySort
	return nil
}

func (m *Model) handleRefresh() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	if top.kind == colLibraries {
		if top.load.err != nil {
			return m.loadLibraries(true)
		}
		lib := top.selectedLibrary()
		if lib == nil {
			return m.loadLibraries(true)
		}
		if lib.ID == playlistsLibraryID {
			return m.loadPlaylists(true)
		}
		return m.loadLibrary(*lib, true)
	}
	return m.loadColumn(top, true)
}

func (m *Model) handleRefreshAll() tea.Cmd {
	m.refreshAllPending = true
	cmds := []tea.Cmd{
		m.loadLibraries(true),
	}
	for _, c := range m.columns[1:] {
		if c.kind == colSeasons || c.kind == colEpisodes || c.kind == colPlaylistItems {
			cmds = append(cmds, m.loadColumn(c, true))
		}
	}
	return tea.Batch(cmds...)
}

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
	target := *item
	if target.LibraryID == "" && top.libraryID != "" {
		target.LibraryID = top.libraryID
	}
	return m.beginSetWatched(target, played)
}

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

func (m *Model) notAvailableHere(action string) tea.Cmd {
	return m.notify(noticeInfo, action+" is not available for this item")
}

func (m *Model) handlePlaylistModal() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	if !m.catalog.HasPlaylists() {
		return m.notify(noticeInfo, "This server has no playlists")
	}
	var item media.ListItem
	if m.catalog.SupportsShowPlaylists() {
		item = top.selectedListTarget()
	} else if v := top.selectedMediaItem(); v != nil {
		item = v
	}
	if item == nil {
		return m.notAvailableHere("Playlists (space)")
	}
	m.playlistModal.beginLoading(item)
	m.playlistModal.setWidth(m.width)
	m.overlay = overlayPlaylists
	return m.beginCheckPlaylists(item)
}

func (m *Model) handleDelete() tea.Cmd {
	top := m.topColumn()
	if top == nil {
		return nil
	}
	switch top.kind {
	case colPlaylistItems:
		if top.playlistSmart {
			return m.notify(noticeInfo, "Smart lists are managed by rules")
		}
		if item := top.selectedListTarget(); item != nil {
			return m.beginRemoveFromPlaylist(top.id, item.GetID())
		}
	case colPlaylists:
		if playlist := top.selectedPlaylist(); playlist != nil {
			if playlist.BuiltIn {
				return m.notify(noticeInfo, playlist.Title+" cannot be deleted")
			}
			m.overlay, m.confirmDelete = overlayConfirmDelete, playlist
			return nil
		}
	default:
		return m.notify(noticeInfo, "Remove (x) only works in playlists")
	}
	return nil
}

func (m *Model) handleNewPlaylist() tea.Cmd {
	if top := m.topColumn(); top == nil || top.kind != colPlaylists {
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
	itemID := item.GetID()
	var cmds []tea.Cmd
	if create {
		title := m.playlistModal.newTitle.Value()
		if title == "" {
			return nil
		}
		cmds = append(cmds, m.beginCreatePlaylist(title, itemID))
	}
	for _, change := range m.playlistModal.changes() {
		if change.Add {
			cmds = append(cmds, m.beginAddToPlaylist(change.PlaylistID, itemID))
		} else {
			cmds = append(cmds, m.beginRemoveFromPlaylist(change.PlaylistID, itemID))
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

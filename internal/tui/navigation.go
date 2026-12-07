package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

// Synthetic library ID used to display Playlists in the root column.
const playlistsLibraryID = "__playlists__"

// pendingSelect selects an item in a library column once it finishes loading,
// then drills into it when open is true (used by Global Search).
type pendingSelect struct {
	libID string
	id    string
	open  bool
}

func (m *Model) topColumn() *listColumn {
	if len(m.columns) == 0 {
		return nil
	}
	return m.columns[len(m.columns)-1]
}

func (m *Model) libraryColumn() *listColumn {
	if len(m.columns) == 0 {
		return nil
	}
	return m.columns[0]
}

func (m *Model) findColumn(kind columnKind, id string, loadID uint64) *listColumn {
	for _, c := range m.columns {
		if c.kind == kind && c.id == id && c.loadID == loadID {
			return c
		}
	}
	return nil
}

func (m *Model) findLibrary(id string) *media.Library {
	for _, lib := range m.libraries {
		if lib.ID == id {
			return &lib
		}
	}
	return nil
}

func (m *Model) libraryName(id string) string {
	if lib := m.findLibrary(id); lib != nil {
		return lib.Name
	}
	return "items"
}

func (m *Model) setLibraries(libs []media.Library) {
	m.libraries = append([]media.Library(nil), libs...)
	entries := make([]media.Library, 0, len(libs)+1)
	entries = append(entries, libs...)
	if m.opts.HasPlaylists {
		entries = append(entries, media.Library{ID: playlistsLibraryID, Name: "Playlists"})
	}
	if root := m.libraryColumn(); root != nil {
		root.replaceItems(media.LibraryItems(entries))
	}
}

func (m *Model) pruneRemovedLibraries() {
	allowed := make(map[string]bool, len(m.libraries))
	for _, lib := range m.libraries {
		allowed[lib.ID] = true
	}
	for id, st := range m.libraryStatus {
		if id == playlistsLibraryID || allowed[id] {
			continue
		}
		if st.cancel != nil {
			st.cancel()
		}
		delete(m.libraryStatus, id)
	}
	if !m.anyLibrarySyncing() {
		m.stopProgressListener()
	}
}

func (m *Model) cancelPendingModal() {
	if m.overlay == overlayPlaylists && m.playlistModal.loading {
		m.overlay = overlayNone
	}
	if m.cancelModal != nil {
		m.cancelModal()
		m.cancelModal = nil
	}
	m.modalSeq++
}

func columnOptions(kind columnKind, libType media.LibraryType) columnConfig {
	switch kind {
	case colLibrary:
		if libType == media.LibraryShow {
			return columnConfig{SortFields: showSortOptions(), DefaultSort: sortTitle}
		}
		return columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle}
	case colEpisodes:
		return columnConfig{SortFields: episodeSortOptions(), DefaultSort: sortEpisodeNum}
	case colPlaylistItems:
		return columnConfig{ShowParent: true}
	default:
		return columnConfig{}
	}
}

func (m *Model) pushLibrary(lib media.Library) tea.Cmd {
	c := newListColumn(lib.Name, columnOptions(colLibrary, lib.Type))
	c.kind = colLibrary
	c.id = lib.ID
	c.library = lib
	c.libraryID = lib.ID
	c.showWatchStatus = m.opts.ShowWatchStatus
	if items, ok := m.catalog.CachedLibraryItems(lib.ID); ok {
		c.replaceItems(items)
	}
	m.columns = append(m.columns, c)
	m.updateLayout()
	return m.loadLibrary(lib, false, false)
}

func (m *Model) pushSeasons(libraryID string, show *media.Show) tea.Cmd {
	c := newListColumn(show.Title, columnOptions(colSeasons, ""))
	c.kind = colSeasons
	c.id = show.ID
	c.libraryID = libraryID
	c.showID = show.ID
	c.showWatchStatus = m.opts.ShowWatchStatus
	if items, ok := m.catalog.CachedSeasons(show.ID); ok {
		c.replaceItems(media.ListItems(items))
	}
	m.columns = append(m.columns, c)
	m.updateLayout()
	return m.loadColumn(c, false)
}

func (m *Model) pushEpisodes(libraryID, showID string, season *media.Season) tea.Cmd {
	title := fmt.Sprintf("%s - S%02d", season.ShowTitle, season.SeasonNum)
	if season.SeasonNum == 0 {
		title = season.ShowTitle + " - Specials"
	}
	c := newListColumn(title, columnOptions(colEpisodes, ""))
	c.kind = colEpisodes
	c.id = season.ID
	c.libraryID = libraryID
	c.showID = showID
	c.showWatchStatus = m.opts.ShowWatchStatus
	if items, ok := m.catalog.CachedEpisodes(season.ID); ok {
		c.replaceItems(media.ListItems(items))
	}
	m.columns = append(m.columns, c)
	m.updateLayout()
	return m.loadColumn(c, false)
}

func (m *Model) pushPlaylists() tea.Cmd {
	c := newListColumn("Playlists", columnOptions(colPlaylists, ""))
	c.kind = colPlaylists
	c.showWatchStatus = m.opts.ShowWatchStatus
	if items, ok := m.catalog.CachedPlaylists(); ok {
		c.replaceItems(media.ListItems(items))
	}
	m.columns = append(m.columns, c)
	m.updateLayout()
	return m.loadPlaylists(false)
}

func (m *Model) pushPlaylistItems(pl *media.Playlist) tea.Cmd {
	c := newListColumn(pl.Title, columnOptions(colPlaylistItems, ""))
	c.kind = colPlaylistItems
	c.id = pl.ID
	c.showWatchStatus = m.opts.ShowWatchStatus
	if items, ok := m.catalog.CachedPlaylistItems(pl.ID); ok {
		c.replaceItems(media.ListItems(items))
	}
	m.columns = append(m.columns, c)
	m.updateLayout()
	return m.loadColumn(c, false)
}

func (m *Model) drillSelected() tea.Cmd {
	top := m.topColumn()
	if top == nil || !top.canDrillInto() {
		return nil
	}
	switch item := top.selectedItem().(type) {
	case *media.Library:
		if item.ID == playlistsLibraryID {
			return m.pushPlaylists()
		}
		return m.pushLibrary(*item)
	case *media.Show:
		return m.pushSeasons(top.libraryID, item)
	case *media.Season:
		return m.pushEpisodes(top.libraryID, top.showID, item)
	case *media.Playlist:
		return m.pushPlaylistItems(item)
	}
	return nil
}

func (m *Model) handleBack() tea.Cmd {
	m.pendingSelect = nil
	m.cancelPendingModal()
	m.popTo(len(m.columns) - 1)
	return nil
}

// popTo closes columns above depth (never the root) and cancels their loads.
func (m *Model) popTo(depth int) {
	keep := max(depth, 1)
	for len(m.columns) > keep {
		c := m.columns[len(m.columns)-1]
		m.columns = m.columns[:len(m.columns)-1]
		if c.cancel != nil {
			c.cancel()
		}
	}
	m.updateLayout()
}

func (m *Model) completePendingSelect(libID string) tea.Cmd {
	p := m.pendingSelect
	c := m.topColumn()
	if p == nil || p.libID != libID || c == nil || c.kind != colLibrary || c.id != libID {
		return nil
	}
	m.pendingSelect = nil
	if !c.selectByID(p.id) {
		return m.notify(noticeError, "Item not found (library may have changed)")
	}
	if !p.open {
		return nil
	}
	if cmd := m.drillSelected(); cmd != nil {
		return cmd
	}
	return m.notify(noticeError, "Navigation failed")
}

// pruneNavigation pops orphaned child columns when a parent list changed and
// no longer contains the item that opened the child column.
func (m *Model) pruneNavigation() {
	for i := 1; i < len(m.columns); i++ {
		child := m.columns[i]
		expected := child.id
		if child.kind == colPlaylists {
			expected = playlistsLibraryID
		}
		parent := m.columns[i-1]
		if !parent.hasContent || parent.hasItem(expected) {
			continue
		}
		m.popTo(i)
		m.pendingSelect = nil
		m.notify(noticeAlert, "Item no longer exists in this view — navigation reset")
		return
	}
}

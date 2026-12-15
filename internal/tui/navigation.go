package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// Synthetic library ID used to display Playlists in the root column.
const playlistsLibraryID = "__playlists__"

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
		if c.kind == kind && c.id == id && c.load.loadID == loadID {
			return c
		}
	}
	return nil
}

func (m *Model) findLibrary(id string) *media.Library {
	for i := range m.libraries {
		if m.libraries[i].ID == id {
			return &m.libraries[i]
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
	entries := make([]media.Library, 0, len(libs)+1)
	entries = append(entries, libs...)
	m.libraries = entries
	for _, lib := range libs {
		if items, ok := m.catalog.CachedLibraryItems(lib.ID); ok {
			m.seedLibraryStatus(lib.ID, len(items))
			m.searchIndex.ReplaceLibrary(lib.ID, items)
		}
	}
	entries = append(entries, media.Library{ID: playlistsLibraryID, Name: "Playlists"})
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
}

func (m *Model) cancelMembershipLoad() {
	if m.overlay == overlayPlaylists && m.playlistModal.loading {
		m.overlay = overlayNone
	}
	if m.cancelMemberships != nil {
		m.cancelMemberships()
		m.cancelMemberships = nil
	}
	m.membershipSeq++
}

func (m *Model) openSelected() tea.Cmd {
	col := m.topColumn()
	if col == nil {
		return nil
	}
	switch item := col.selectedItem().(type) {
	case *media.Library:
		if item.ID == playlistsLibraryID {
			return m.openPlaylists()
		}
		return m.openLibrary(*item)
	case *media.Show:
		return m.openSeasons(col.libraryID, item)
	case *media.Season:
		return m.openEpisodes(col.libraryID, item)
	case *media.Playlist:
		return m.openPlaylist(item)
	case *media.Item:
		return m.beginPlayback(*item, item.ResumePosition())
	}
	return nil
}

func (m *Model) navigateToSearchResult(item search.Entry) tea.Cmd {
	m.cancelMembershipLoad()
	m.popTo(1)
	lib := m.findLibrary(item.LibraryID)
	if lib == nil {
		return m.footer.show(noticeError, "Library no longer available")
	}
	root := m.libraryColumn()
	root.clearFilter()
	root.selectByID(lib.ID)
	cmd := m.openLibrary(*lib)
	top := m.topColumn()
	if top == nil || !top.selectByID(item.ID) {
		return tea.Batch(cmd, m.footer.show(noticeError, "Item not found (library may have changed)"))
	}
	if show, ok := top.selectedItem().(*media.Show); ok {
		return tea.Batch(cmd, m.openSeasons(lib.ID, show))
	}
	return cmd
}

func (m *Model) openLibrary(lib media.Library) tea.Cmd {
	fields := movieSortOptions()
	if lib.Type == media.LibraryShow {
		fields = showSortOptions()
	}
	c := newListColumn(lib.Name, columnConfig{SortFields: fields, DefaultSort: sortTitle})
	c.kind = colLibrary
	c.id = lib.ID
	c.libraryID = lib.ID
	return m.pushColumn(c)
}

func (m *Model) openSeasons(libraryID string, show *media.Show) tea.Cmd {
	c := newListColumn(show.Title, columnConfig{})
	c.kind = colSeasons
	c.id = show.ID
	c.libraryID = libraryID
	return m.pushColumn(c)
}

func (m *Model) openEpisodes(libraryID string, season *media.Season) tea.Cmd {
	title := fmt.Sprintf("%s - S%02d", season.ShowTitle, season.SeasonNum)
	if season.SeasonNum == 0 {
		title = season.ShowTitle + " - Specials"
	}
	c := newListColumn(title, columnConfig{SortFields: episodeSortOptions(), DefaultSort: sortEpisodeNum})
	c.kind = colEpisodes
	c.id = season.ID
	c.libraryID = libraryID
	return m.pushColumn(c)
}

func (m *Model) openPlaylists() tea.Cmd {
	c := newListColumn("Playlists", columnConfig{})
	c.kind = colPlaylists
	c.id = playlistsLibraryID
	return m.pushColumn(c)
}

func (m *Model) openPlaylist(pl *media.Playlist) tea.Cmd {
	c := newListColumn(pl.Title, columnConfig{ShowParent: true})
	c.kind = colPlaylistItems
	c.id = pl.ID
	return m.pushColumn(c)
}

func (m *Model) currentPlaylist() *media.Playlist {
	if len(m.columns) < 2 || m.topColumn().kind != colPlaylistItems {
		return nil
	}
	parent := m.columns[len(m.columns)-2]
	pl, _ := parent.itemByID(m.topColumn().id).(*media.Playlist)
	return pl
}

func (m *Model) pushColumn(c *listColumn) tea.Cmd {
	if c.sharesLoad() {
		c.load = &m.statusFor(c.id).loadState
	}
	c.showWatchStatus = m.opts.ShowWatchStatus
	m.populateFromCache(c)
	m.columns = append(m.columns, c)
	m.updateLayout()
	return m.loadColumn(c, normalLoad)
}

func (m *Model) handleBack() tea.Cmd {
	m.cancelMembershipLoad()
	m.popTo(len(m.columns) - 1)
	return nil
}

// popTo closes columns above depth (never the root) and cancels column-owned loads.
func (m *Model) popTo(depth int) {
	keep := max(depth, 1)
	for len(m.columns) > keep {
		c := m.columns[len(m.columns)-1]
		m.columns = m.columns[:len(m.columns)-1]
		if !c.sharesLoad() && c.load.cancel != nil {
			c.load.cancel()
		}
	}
	m.updateLayout()
}

// reconcileNavigation updates titles and closes children removed by a parent refresh.
func (m *Model) reconcileNavigation() {
	for i := 1; i < len(m.columns); i++ {
		child := m.columns[i]
		parent := m.columns[i-1]
		if !parent.hasContent || child.id == "" {
			continue
		}
		if item := parent.itemByID(child.id); item != nil {
			if child.kind == colPlaylistItems || child.kind == colLibrary {
				child.title = item.GetTitle()
			}
			continue
		}
		m.popTo(i)
		m.footer.show(noticeAlert, "Item no longer exists in this view — navigation reset")
		return
	}
	m.updateLayout()
}

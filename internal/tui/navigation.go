package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

func (m *Model) cancelPendingModal() {
	if m.overlay == overlayPlaylists && m.playlistModal.loading {
		m.overlay = overlayNone
	}
	m.requests.stop("playlist-modal")
}

// pendingSelect selects id in the column showing key once that column has
// content, then opens the item if open is set. Search results use it to reach
// an item whose library may still be loading.
type pendingSelect struct {
	key, id string
	open    bool
}

// columnOptions describes what a column of each collection kind offers.
func columnOptions(col catalog.Collection) columnConfig {
	switch col.Kind {
	case catalog.KindLibrary:
		if col.LibraryType == media.LibraryShow {
			return columnConfig{SortFields: showSortOptions(), DefaultSort: sortTitle}
		}
		return columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle}
	case catalog.KindEpisodes:
		return columnConfig{SortFields: episodeSortOptions(), DefaultSort: sortEpisodeNum}
	case catalog.KindPlaylistItems:
		return columnConfig{ShowParent: true}
	default:
		return columnConfig{}
	}
}

func (m *Model) pushColumn(col catalog.Collection, title string) tea.Cmd {
	c := newListColumn(title, columnOptions(col))
	c.collection = col
	c.showWatchStatus = m.opts.ShowWatchStatus
	m.columns = append(m.columns, c)
	if st := m.collection(col); st.Known {
		c.replaceItems(st.Items)
	}
	m.updateLayout()
	return m.loadCollection(col, catalog.UseCache, false)
}

func (m *Model) drillSelected() tea.Cmd {
	top := m.topColumn()
	if top == nil || !top.canDrillInto() {
		return nil
	}
	parent, _ := m.topCollection()
	switch item := top.selectedItem().(type) {
	case *media.Library:
		if item.ID == playlistsLibraryID {
			return m.pushColumn(catalog.Playlists(), "Playlists")
		}
		return m.pushColumn(catalog.Library(*item), item.Name)
	case *media.Show:
		return m.pushColumn(catalog.Seasons(parent.LibraryID, item.ID), item.Title)
	case *media.Season:
		title := fmt.Sprintf("%s - S%02d", item.ShowTitle, item.SeasonNum)
		if item.SeasonNum == 0 {
			title = item.ShowTitle + " - Specials"
		}
		return m.pushColumn(catalog.Episodes(parent.LibraryID, parent.ShowID, item.ID), title)
	case *media.Playlist:
		return m.pushColumn(catalog.PlaylistItems(item.ID), item.Title)
	}
	return nil
}

func (m *Model) handleBack() tea.Cmd {
	m.pendingSelect = nil
	m.cancelPendingModal()
	m.popTo(len(m.columns) - 1)
	return nil
}

// popTo closes the columns above depth, never the root, and detaches their
// foreground loads.
func (m *Model) popTo(depth int) {
	keep := max(depth, 1)
	for len(m.columns) > keep {
		c := m.columns[len(m.columns)-1]
		m.columns = m.columns[:len(m.columns)-1]
		m.requests.stop(viewOwner(c.collection))
		m.updateCollectionFeedback(c.collection)
	}
	m.updateLayout()
}

// trySelect completes a pending selection in the column showing key. Until
// the load is final the item may still arrive, so a miss keeps waiting.
func (m *Model) trySelect(key string, final bool) tea.Cmd {
	p := m.pendingSelect
	c := m.topColumn()
	if p == nil || p.key != key || c == nil || c.collection.Key() != key {
		return nil
	}
	if !c.selectByID(p.id) {
		if !final {
			return nil
		}
		m.pendingSelect = nil
		return m.notify(noticeError, "Item not found (library may have changed)")
	}
	m.pendingSelect = nil
	if !p.open {
		return nil
	}
	if cmd := m.drillSelected(); cmd != nil {
		return cmd
	}
	return m.notify(noticeError, "Navigation failed")
}

// pruneNavigation revalidates the navigation ancestry when an authoritative
// parent snapshot changes so retained columns cannot keep an orphaned parent.
func (m *Model) pruneNavigation() {
	for i := 1; i < len(m.columns); i++ {
		col := m.columns[i].collection
		expected := col.ID
		if col.Kind == catalog.KindPlaylists {
			expected = playlistsLibraryID
		}
		parent := m.columns[i-1]
		if !parent.hasContent {
			continue
		}
		if parent.selectByID(expected) {
			continue
		}
		m.popTo(i)
		m.pendingSelect = nil
		m.notify(noticeAlert, "Item no longer exists in this view — navigation reset")
		return
	}
}

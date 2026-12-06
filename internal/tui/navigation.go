package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

func (m *Model) cancelPendingModal() {
	if m.overlay == overlayPlaylists && m.playlistModal.IsLoading() {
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
func columnOptions(kind catalog.Kind) columnConfig {
	switch kind {
	case catalog.Movies:
		return columnConfig{SortFields: movieSortOptions(), DefaultSort: sortTitle}
	case catalog.Shows:
		return columnConfig{SortFields: showSortOptions(), DefaultSort: sortTitle}
	case catalog.Mixed:
		return columnConfig{SortFields: mixedSortOptions(), DefaultSort: sortTitle}
	case catalog.Episodes:
		return columnConfig{SortFields: episodeSortOptions(), DefaultSort: sortEpisodeNum}
	case catalog.PlaylistItems:
		return columnConfig{ShowParent: true}
	default:
		return columnConfig{}
	}
}

func (m *Model) pushColumn(r catalog.Collection, title string) tea.Cmd {
	col := newListColumn(title, columnOptions(r.Kind))
	col.collection = r
	col.SetShowWatchStatus(m.opts.ShowWatchStatus)
	m.columns = append(m.columns, col)
	if st := m.collection(r); st.Known {
		col.ReplaceItems(st.Snapshot.Items)
	}
	m.updateLayout()
	return m.loadResource(r, catalog.Browse, false)
}

func (m *Model) drillSelected() tea.Cmd {
	top := m.topColumn()
	if top == nil || !top.CanDrillInto() {
		return nil
	}
	parent, _ := m.topResource()
	switch item := top.SelectedItem().(type) {
	case *media.Library:
		if item.ID == playlistsLibraryID {
			return m.pushColumn(catalog.Collection{Kind: catalog.Playlists}, "Playlists")
		}
		return m.pushColumn(catalog.LibraryCollection(*item), item.Name)
	case *media.Show:
		return m.pushColumn(catalog.Collection{Kind: catalog.Seasons, ID: item.ID, LibraryID: parent.LibraryID, ShowID: item.ID}, item.Title)
	case *media.Season:
		title := fmt.Sprintf("%s - S%02d", item.ShowTitle, item.SeasonNum)
		if item.SeasonNum == 0 {
			title = item.ShowTitle + " - Specials"
		}
		return m.pushColumn(catalog.Collection{Kind: catalog.Episodes, ID: item.ID, LibraryID: parent.LibraryID, ShowID: parent.ShowID}, title)
	case *media.Playlist:
		return m.pushColumn(catalog.Collection{Kind: catalog.PlaylistItems, ID: item.ID}, item.Title)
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
		col := m.columns[len(m.columns)-1]
		m.columns = m.columns[:len(m.columns)-1]
		m.requests.stop(viewOwner(col.collection))
		m.updateResourceFeedback(col.collection)
	}
	m.updateLayout()
}

// trySelect completes a pending selection in the column showing key. Until
// the load is final the item may still arrive, so a miss keeps waiting.
func (m *Model) trySelect(key string, final bool) tea.Cmd {
	p := m.pendingSelect
	col := m.topColumn()
	if p == nil || p.key != key || col == nil || col.collection.Key() != key {
		return nil
	}
	if !col.SetSelectedByID(p.id) {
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

// Revalidate the navigation ancestry when an authoritative parent snapshot
// changes. Retained columns cannot silently acquire a different parent.
func (m *Model) pruneNavigation() {
	for i := 1; i < len(m.columns); i++ {
		r := m.columns[i].collection
		expected := r.ID
		if r.Kind == catalog.Playlists {
			expected = playlistsLibraryID
		}
		parent := m.columns[i-1]
		if !parent.HasContent() {
			continue
		}
		if parent.SetSelectedByID(expected) {
			continue
		}
		m.popTo(i)
		m.pendingSelect = nil
		m.notify(noticeAlert, "Item no longer exists in this view — navigation reset")
		return
	}
}

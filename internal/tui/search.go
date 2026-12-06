package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// refreshSearch updates global search results synchronously from the in-memory
// index for the current query.
func (m *Model) refreshSearch() {
	query := m.globalSearch.Query()
	if query == "" {
		m.globalSearch.SetResults(nil)
		return
	}
	m.globalSearch.SetResults(m.searchIndex.Search(query, m.libraries))
}

func (m *Model) navigateToSearchResult(item search.Entry) tea.Cmd {
	m.pendingSelect = nil
	m.cancelPendingModal()
	m.popTo(1)
	lib := m.findLibrary(item.LibraryID)
	if lib == nil {
		return m.notify(noticeError, "Library no longer available")
	}
	m.libraryColumn().SetSelectedByID(lib.ID)
	r := catalog.LibraryCollection(*lib)
	m.pendingSelect = &pendingSelect{key: r.Key(), id: item.Item.GetID(), open: item.Type == media.TypeShow}
	return tea.Batch(m.pushColumn(r, lib.Name), m.trySelect(r.Key(), false))
}

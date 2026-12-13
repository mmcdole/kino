package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

// loadState tracks one in-flight fetch (shared between a libraryStatus and any
// open column viewing that library or playlists, or owned by a single column).
type loadState struct {
	loading     bool
	showSpinner bool
	err         error
	loadID      uint64
	cancel      context.CancelFunc
}

func (m *Model) beginLoad(state *loadState) (context.Context, uint64) {
	if state.cancel != nil {
		state.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.nextLoadID++
	*state = loadState{loading: true, loadID: m.nextLoadID, cancel: cancel}
	return ctx, state.loadID
}

func (l *loadState) finish(err error) {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.loading = false
	l.showSpinner = false
	l.err = err
}

// libraryStatus tracks one library's (or Playlists') item count and sync state
// for the root column, inspector, and footer.
type libraryStatus struct {
	loadState
	count int
	known bool
	stale bool
}

func (s *libraryStatus) finishSync(count int, err error) {
	s.loadState.finish(err)
	if err != nil {
		if s.known {
			s.stale = true
		}
		return
	}
	s.known = true
	s.stale = false
	s.count = count
}

func (m *Model) statusFor(id string) *libraryStatus {
	st := m.libraryStatus[id]
	if st == nil {
		st = &libraryStatus{}
		m.libraryStatus[id] = st
	}
	return st
}

func (m *Model) seedLibraryStatus(id string, count int) {
	st := m.statusFor(id)
	if !st.known {
		st.count = count
		st.known = true
		st.stale = true
	}
}

func (m *Model) loadLibraries(force bool) tea.Cmd {
	root := m.libraryColumn()
	if root == nil {
		return nil
	}
	ctx, id := m.beginLoad(root.load)
	return tea.Batch(
		fetchLibrariesCmd(m.catalog, ctx, id, force),
		showSpinnerCmd(id),
	)
}

func (m *Model) loadLibrary(lib media.Library, force bool) tea.Cmd {
	st := m.statusFor(lib.ID)
	if !force && st.loading {
		return nil
	}
	ctx, id := m.beginLoad(&st.loadState)
	return tea.Batch(
		fetchLibraryItemsCmd(m.catalog, ctx, lib, id, force),
		showSpinnerCmd(id),
	)
}

func (m *Model) loadPlaylists(force bool) tea.Cmd {
	st := m.statusFor(playlistsLibraryID)
	if !force && st.loading {
		return nil
	}
	ctx, id := m.beginLoad(&st.loadState)
	return tea.Batch(
		fetchPlaylistsCmd(m.catalog, ctx, id, force),
		showSpinnerCmd(id),
	)
}

func (m *Model) loadColumn(c *listColumn, force bool) tea.Cmd {
	switch c.kind {
	case colLibraries:
		return m.loadLibraries(force)
	case colLibrary:
		lib := m.findLibrary(c.id)
		if lib == nil {
			return nil
		}
		return m.loadLibrary(*lib, force)
	case colPlaylists:
		return m.loadPlaylists(force)
	}
	ctx, id := m.beginLoad(c.load)
	return tea.Batch(
		fetchColumnCmd(m.catalog, ctx, c.kind, c.id, id, force),
		showSpinnerCmd(id),
	)
}

func (m *Model) syncAllLibraries(force bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, lib := range m.libraries {
		cmds = append(cmds, m.loadLibrary(lib, force))
	}
	if m.catalog.HasPlaylists() {
		cmds = append(cmds, m.loadPlaylists(force))
	}
	return tea.Batch(cmds...)
}

func (m *Model) handleLibrariesLoaded(msg librariesLoadedMsg) tea.Cmd {
	root := m.libraryColumn()
	if root == nil || root.load.loadID != msg.loadID {
		return nil
	}
	root.load.finish(msg.err)
	forceAll := m.refreshAllPending
	m.refreshAllPending = false
	if msg.err != nil {
		return m.notifyError("Loading libraries", msg.err)
	}
	m.setLibraries(msg.libs)
	m.pruneRemovedLibraries()
	m.reconcileNavigation()
	return m.syncAllLibraries(forceAll)
}

func (m *Model) handleLibraryLoaded(msg libraryLoadedMsg) tea.Cmd {
	st := m.libraryStatus[msg.libID]
	if st == nil || st.loadID != msg.loadID {
		return nil
	}
	st.finishSync(len(msg.items), msg.err)
	if msg.err != nil {
		return m.notifyError("Loading "+m.libraryName(msg.libID), msg.err)
	}
	m.searchIndex.ReplaceLibrary(msg.libID, msg.items)
	if m.overlay == overlaySearch {
		m.refreshSearch()
	}
	for _, c := range m.columns {
		if c.kind == colLibrary && c.id == msg.libID {
			c.replaceItems(msg.items)
		}
	}
	m.reconcileNavigation()
	return nil
}

func (m *Model) handleColumnLoaded(msg columnLoadedMsg) tea.Cmd {
	col := m.findColumn(msg.kind, msg.id, msg.loadID)
	if col == nil {
		return nil
	}
	col.load.finish(msg.err)
	if msg.err != nil {
		return m.notifyError("Loading "+col.title, msg.err)
	}
	col.replaceItems(msg.items)
	if msg.kind == colSeasons || msg.kind == colPlaylistItems {
		m.reconcileNavigation()
	}
	return nil
}

func (m *Model) handlePlaylistsLoaded(msg playlistsLoadedMsg) tea.Cmd {
	st := m.libraryStatus[playlistsLibraryID]
	if st == nil || st.loadID != msg.loadID {
		return nil
	}
	st.finishSync(len(msg.items), msg.err)
	if msg.err != nil {
		return m.notifyError("Loading playlists", msg.err)
	}
	for _, c := range m.columns {
		if c.kind == colPlaylists {
			c.replaceItems(media.ListItems(msg.items))
		}
	}
	m.reconcileNavigation()
	return nil
}

// populateFromCache paints a column immediately, even if its data is stale.
func (m *Model) populateFromCache(c *listColumn) {
	switch c.kind {
	case colLibrary:
		if items, ok := m.catalog.CachedLibraryItems(c.id); ok {
			c.replaceItems(items)
		}
	case colSeasons:
		if items, ok := m.catalog.CachedSeasons(c.id); ok {
			c.replaceItems(media.ListItems(items))
		}
	case colEpisodes:
		if items, ok := m.catalog.CachedEpisodes(c.id); ok {
			c.replaceItems(media.ListItems(items))
		}
	case colPlaylists:
		if items, ok := m.catalog.CachedPlaylists(); ok {
			c.replaceItems(media.ListItems(items))
		}
	case colPlaylistItems:
		if items, ok := m.catalog.CachedPlaylistItems(c.id); ok {
			c.replaceItems(items)
		}
	}
}

// SetWatched patches playable items and their parent counts in the cache.
func (m *Model) refreshOpenColumnsFromCache() {
	for _, c := range m.columns {
		if c.kind == colLibraries || c.kind == colPlaylists {
			continue
		}
		m.populateFromCache(c)
		if c.kind == colLibrary {
			m.searchIndex.ReplaceLibrary(c.id, c.items)
		}
	}
	if m.overlay == overlaySearch {
		m.refreshSearch()
	}
}

func (m *Model) revealSpinner(loadID uint64) {
	for _, st := range m.libraryStatus {
		if st.loading && st.loadID == loadID {
			st.showSpinner = true
		}
	}
	for _, c := range m.columns {
		if c.load.loading && c.load.loadID == loadID {
			c.load.showSpinner = true
		}
	}
}

func (m *Model) animating() bool {
	if len(m.pending) > 0 {
		return true
	}
	for _, st := range m.libraryStatus {
		if st.loading && st.showSpinner {
			return true
		}
	}
	for _, c := range m.columns {
		if c.load.loading && c.load.showSpinner {
			return true
		}
	}
	return false
}

func (m *Model) activeSyncCount() int {
	n := 0
	for _, st := range m.libraryStatus {
		if st.loading && st.showSpinner {
			n++
		}
	}
	return n
}

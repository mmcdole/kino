package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

type loadMode uint8

const (
	normalLoad    loadMode = iota
	forcedLoad             // bypass the cache on startup or after a mutation
	manualRefresh          // bypass the cache and briefly acknowledge success
)

type clearRefreshMsg struct {
	state  *loadState
	loadID uint64
}

// loadState tracks one in-flight fetch (shared between a libraryStatus and any
// open column viewing that library or playlists, or owned by a single column).
type loadState struct {
	mode        loadMode
	loading     bool
	showSpinner bool
	err         error
	loadID      uint64
	cancel      context.CancelFunc
}

func (m *Model) beginLoad(state *loadState, mode loadMode) (context.Context, uint64) {
	if state.cancel != nil {
		state.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.nextLoadID++
	*state = loadState{mode: mode, loading: true, loadID: m.nextLoadID, cancel: cancel}
	return ctx, state.loadID
}

func (l *loadState) finish(err error) tea.Cmd {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.loading = false
	l.showSpinner = false
	l.err = err
	if !l.refreshed() {
		return nil
	}
	msg := clearRefreshMsg{l, l.loadID}
	return tea.Tick(1500*time.Millisecond, func(time.Time) tea.Msg { return msg })
}

func (l *loadState) refreshed() bool {
	return l.mode == manualRefresh && !l.loading && l.err == nil
}

// libraryStatus tracks one library's (or Playlists') item count and sync state
// for the root column, inspector, and footer.
type libraryStatus struct {
	loadState
	count int
	known bool
	stale bool
}

func (s *libraryStatus) finishSync(count int, err error) tea.Cmd {
	cmd := s.loadState.finish(err)
	if err != nil {
		if s.known {
			s.stale = true
		}
		return nil
	}
	s.known = true
	s.stale = false
	s.count = count
	return cmd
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

func (m *Model) loadLibraries(mode loadMode) tea.Cmd {
	root := m.libraryColumn()
	if root == nil {
		return nil
	}
	ctx, id := m.beginLoad(root.load, mode)
	return tea.Batch(
		fetchLibrariesCmd(ctx, m.catalog, id, mode != normalLoad),
		showSpinnerCmd(id),
	)
}

func (m *Model) loadLibrary(lib media.Library, mode loadMode) tea.Cmd {
	st := m.statusFor(lib.ID)
	if mode == normalLoad && st.loading {
		return nil
	}
	ctx, id := m.beginLoad(&st.loadState, mode)
	return tea.Batch(
		fetchLibraryItemsCmd(ctx, m.catalog, lib, id, mode != normalLoad),
		showSpinnerCmd(id),
	)
}

func (m *Model) loadPlaylists(mode loadMode) tea.Cmd {
	st := m.statusFor(playlistsLibraryID)
	if mode == normalLoad && st.loading {
		return nil
	}
	ctx, id := m.beginLoad(&st.loadState, mode)
	return tea.Batch(
		fetchPlaylistsCmd(ctx, m.catalog, id, mode != normalLoad),
		showSpinnerCmd(id),
	)
}

func (m *Model) loadColumn(c *listColumn, mode loadMode) tea.Cmd {
	switch c.kind {
	case colLibraries:
		return m.loadLibraries(mode)
	case colLibrary:
		lib := m.findLibrary(c.id)
		if lib == nil {
			return nil
		}
		return m.loadLibrary(*lib, mode)
	case colPlaylists:
		return m.loadPlaylists(mode)
	}
	ctx, id := m.beginLoad(c.load, mode)
	return tea.Batch(
		fetchColumnCmd(ctx, m.catalog, c.kind, c.id, id, mode != normalLoad),
		showSpinnerCmd(id),
	)
}

func (m *Model) syncAllLibraries(mode loadMode) tea.Cmd {
	var cmds []tea.Cmd
	for _, lib := range m.libraries {
		cmds = append(cmds, m.loadLibrary(lib, mode))
	}
	cmds = append(cmds, m.loadPlaylists(mode))
	return tea.Batch(cmds...)
}

func (m *Model) handleLibrariesLoaded(msg librariesLoadedMsg) tea.Cmd {
	root := m.libraryColumn()
	if root == nil || root.load.loadID != msg.loadID {
		return nil
	}
	ack := root.load.finish(msg.err)
	forceAll := m.refreshAllPending
	m.refreshAllPending = false
	if msg.err != nil {
		return m.footer.report("Loading libraries", msg.err)
	}
	m.setLibraries(msg.libs)
	m.pruneRemovedLibraries()
	m.reconcileNavigation()
	mode := normalLoad
	if forceAll {
		mode = manualRefresh
	}
	return tea.Batch(ack, m.syncAllLibraries(mode))
}

func (m *Model) handleLibraryLoaded(msg libraryLoadedMsg) tea.Cmd {
	st := m.libraryStatus[msg.libID]
	if st == nil || st.loadID != msg.loadID {
		return nil
	}
	ack := st.finishSync(len(msg.items), msg.err)
	if msg.err != nil {
		return m.footer.report("Loading "+m.libraryName(msg.libID), msg.err)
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
	return ack
}

func (m *Model) handleColumnLoaded(msg columnLoadedMsg) tea.Cmd {
	col := m.findColumn(msg.kind, msg.id, msg.loadID)
	if col == nil {
		return nil
	}
	ack := col.load.finish(msg.err)
	if msg.err != nil {
		return m.footer.report("Loading "+col.title, msg.err)
	}
	col.replaceItems(msg.items)
	if msg.kind == colSeasons || msg.kind == colPlaylistItems {
		m.reconcileNavigation()
	}
	return ack
}

func (m *Model) handlePlaylistsLoaded(msg playlistsLoadedMsg) tea.Cmd {
	st := m.libraryStatus[playlistsLibraryID]
	if st == nil || st.loadID != msg.loadID {
		return nil
	}
	ack := st.finishSync(len(msg.items), msg.err)
	if msg.err != nil {
		return m.footer.report("Loading playlists", msg.err)
	}
	for _, c := range m.columns {
		if c.kind == colPlaylists {
			c.replaceItems(media.ListItems(msg.items))
		}
	}
	m.reconcileNavigation()
	return ack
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

package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// Catalog is the media backend the TUI browses and updates. All caching,
// disk persistence, and server calls live behind this interface.
type Catalog interface {
	CachedLibraries() ([]media.Library, bool)
	CachedLibraryItems(libID string) ([]media.ListItem, bool)
	CachedSeasons(showID string) ([]*media.Season, bool)
	CachedEpisodes(seasonID string) ([]*media.Item, bool)
	CachedPlaylists() ([]*media.Playlist, bool)
	CachedPlaylistItems(playlistID string) ([]*media.Item, bool)

	Libraries(ctx context.Context, force bool) ([]media.Library, error)
	LibraryItems(ctx context.Context, lib media.Library, opts catalog.FetchOptions) ([]media.ListItem, error)
	Seasons(ctx context.Context, showID string, force bool) ([]*media.Season, error)
	Episodes(ctx context.Context, seasonID string, force bool) ([]*media.Item, error)
	Playlists(ctx context.Context, force bool) ([]*media.Playlist, error)
	PlaylistItems(ctx context.Context, playlistID string, force bool) ([]*media.Item, error)
	Summary(ctx context.Context, itemID string) (string, error)

	SetWatched(ctx context.Context, item media.Item, played bool) error
	CreatePlaylist(ctx context.Context, title, itemID string) error
	AddToPlaylist(ctx context.Context, playlistID, itemID string) error
	RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error
	DeletePlaylist(ctx context.Context, playlistID string) error
	CheckPlaylists(ctx context.Context, itemID string) ([]*media.Playlist, map[string]bool, error)
}

// Playback opens a media item in an external player starting at offset at.
type Playback interface {
	Play(ctx context.Context, item media.Item, at time.Duration) error
}

// Options configures the TUI's display preferences, server capabilities, and
// optional lifecycle hooks.
type Options struct {
	ShowWatchStatus   bool
	ShowLibraryCounts bool
	HasPlaylists      bool         // server supports playlists: show Playlists row and playlist actions
	FetchSummaries    bool         // listings leave out synopses: the inspector asks for them
	Logout            func() error // clears credentials on sign-out; optional
}

// overlay is whatever is drawn over the columns and receives keys first.
type overlay uint8

const (
	overlayNone overlay = iota
	overlayHelp
	overlayConfirmLogout
	overlayConfirmDelete
	overlaySearch
	overlaySort
	overlayPlaylists
	overlayInput
)

// outcome is what an overlay reports after handling input.
type outcome uint8

const (
	outcomeContinue outcome = iota
	outcomeSubmit
	outcomeCancel
)

// libraryStatus tracks one library's (or Playlists') count and sync status
// for the root column, inspector, and footer.
type libraryStatus struct {
	count       int
	known       bool
	stale       bool
	syncing     bool
	showSpinner bool
	loaded      int
	total       int
	err         error
	loadID      uint64
	cancel      context.CancelFunc
}

func (s *libraryStatus) beginSync(loadID uint64, cancel context.CancelFunc) {
	if s.cancel != nil {
		s.cancel()
	}
	s.syncing = true
	s.showSpinner = false
	s.loaded = 0
	s.total = 0
	s.err = nil
	s.loadID = loadID
	s.cancel = cancel
}

func (s *libraryStatus) finishSync(count int, err error) {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.syncing = false
	s.showSpinner = false
	s.loaded = 0
	s.total = 0
	s.err = err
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

// Model is the Bubble Tea model for the whole application.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc

	overlay       overlay
	ready         bool
	width, height int
	spinnerFrame  int
	ticking       bool // a spinner tick is scheduled
	showInspector bool
	loggedOut     bool
	loggingOut    bool

	catalog     Catalog
	playback    Playback
	searchIndex *search.Index
	opts        Options

	columns       []*listColumn
	inspector     inspector
	searchModal   searchModal
	sortModal     sortModal
	playlistModal playlistModal
	inputModal    inputModal

	libraries         []media.Library
	libraryStatus     map[string]*libraryStatus
	nextLoadID        uint64
	refreshAllPending bool // set by R so handleLibrariesLoaded forces full library refreshes

	// progressCh carries pagination progress ticks from LibraryItems calls.
	progressCh     chan progressMsg
	progressCtx    context.Context
	cancelProgress context.CancelFunc

	// pending tracks in-flight mutations and playback launches by target key.
	pending       map[string]bool
	modalSeq      uint64
	cancelModal   context.CancelFunc
	notice        notice
	noticeSeq     int
	pendingSelect *pendingSelect
	confirmDelete *media.Playlist

	summaries     map[string]string // fetched synopses by item ID; "" when none
	summaryWanted string
	summarySeq    uint64
	cancelSummary context.CancelFunc
}

func New(ctx context.Context, cat Catalog, playback Playback, opts Options) *Model {
	ctx, cancel := context.WithCancel(ctx)
	statuses := make(map[string]*libraryStatus)
	m := &Model{
		ctx:           ctx,
		cancel:        cancel,
		catalog:       cat,
		playback:      playback,
		searchIndex:   search.NewIndex(),
		opts:          opts,
		inspector:     inspector{libraryStatus: statuses},
		searchModal:   newSearchModal(),
		playlistModal: newPlaylistModal(),
		inputModal:    newInputModal(),
		libraryStatus: statuses,
		progressCh:    make(chan progressMsg, 32),
		pending:       make(map[string]bool),
		summaries:     make(map[string]string),
	}

	root := newListColumn("Libraries", columnConfig{})
	root.kind = colLibraries
	root.libraryStatus = statuses
	root.showWatchStatus = opts.ShowWatchStatus
	root.showLibraryCounts = opts.ShowLibraryCounts
	m.columns = []*listColumn{root}

	// Paint immediately from disk/memory cache if available.
	if libs, ok := cat.CachedLibraries(); ok {
		m.setLibraries(libs)
		for _, lib := range libs {
			if items, ok := cat.CachedLibraryItems(lib.ID); ok {
				m.seedLibraryStatus(lib.ID, len(items))
				m.searchIndex.ReplaceLibrary(lib.ID, items)
			}
		}
	}
	if opts.HasPlaylists {
		if pls, ok := cat.CachedPlaylists(); ok {
			m.seedLibraryStatus(playlistsLibraryID, len(pls))
		}
	}
	return m
}

// LoggedOut reports whether the session ended via an explicit sign-out.
func (m *Model) LoggedOut() bool { return m.loggedOut }

func (m *Model) Init() tea.Cmd {
	return m.loadLibraries(true)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	m.updateInspector()
	cmd = tea.Batch(cmd, m.wantSummary())
	if !m.ticking && m.animating() {
		m.ticking = true
		cmd = tea.Batch(cmd, tick())
	}
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	if m.loggingOut {
		if result, ok := msg.(logoutCompleteMsg); ok {
			if result.err != nil {
				m.loggingOut = false
				m.overlay = overlayNone
				return m.notifyError("Logout failed", result.err)
			}
			m.loggedOut = true
			m.cancel()
			return tea.Quit
		}
		return nil
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height, m.ready = msg.Width, msg.Height, true
		m.updateLayout()
		return nil
	case tea.KeyMsg:
		return m.handleKeyMsg(msg)
	case tickMsg:
		m.spinnerFrame++
		for _, col := range m.columns {
			col.spinnerFrame = m.spinnerFrame
		}
		if !m.animating() {
			m.ticking = false
			return nil
		}
		return tick()
	case showSpinnerMsg:
		m.revealSpinner(msg.loadID)
		return nil
	case progressMsg:
		return m.handleProgress(msg)
	case librariesLoadedMsg:
		return m.handleLibrariesLoaded(msg)
	case libraryLoadedMsg:
		return m.handleLibraryLoaded(msg)
	case columnLoadedMsg:
		return m.handleColumnLoaded(msg)
	case playlistsLoadedMsg:
		return m.handlePlaylistsLoaded(msg)
	case watchedMsg:
		return m.handleWatched(msg)
	case playlistActionMsg:
		return m.handlePlaylistAction(msg)
	case playbackMsg:
		return m.handlePlayback(msg)
	case playlistModalDataMsg:
		if msg.seq != m.modalSeq {
			return nil
		}
		if m.cancelModal != nil {
			m.cancelModal()
			m.cancelModal = nil
		}
		if msg.err != nil {
			m.overlay = overlayNone
			return m.notifyError("Loading playlists", msg.err)
		}
		m.playlistModal.open(msg.playlists, msg.contains, &msg.item)
		m.playlistModal.setWidth(m.width)
		return nil
	case clearNoticeMsg:
		m.expireNotice(msg.Seq)
		return nil
	case summaryDebounceMsg:
		return m.startSummary(msg)
	case summaryMsg:
		m.finishSummary(msg)
		return nil
	}

	// Forward non-key messages (e.g. cursor blink) to the active text-input modal.
	switch m.overlay {
	case overlaySearch:
		cmd, _ := m.searchModal.update(msg)
		return cmd
	case overlayInput:
		cmd, _ := m.inputModal.update(msg)
		return cmd
	case overlayPlaylists:
		cmd, _, _ := m.playlistModal.update(msg)
		return cmd
	}
	return nil
}

// ----------------------------------------------------------------------------
// Loading & sync orchestration
// ----------------------------------------------------------------------------

func (m *Model) allocLoadID() uint64 {
	m.nextLoadID++
	return m.nextLoadID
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
	id := m.allocLoadID()
	ctx, cancel := context.WithCancel(m.ctx)
	root.beginLoad(id, cancel)
	return tea.Batch(
		fetchLibrariesCmd(m.catalog, ctx, id, force),
		showSpinnerCmd(id),
	)
}

func (m *Model) attachSyncToColumns(kind columnKind, id string, st *libraryStatus) {
	for _, c := range m.columns {
		if c.kind == kind && c.id == id {
			c.loading = true
			c.showSpinner = st.showSpinner
			c.loaded = st.loaded
			c.total = st.total
			c.err = nil
			c.loadID = st.loadID
		}
	}
}

func (m *Model) loadLibrary(lib media.Library, force, countCheck bool) tea.Cmd {
	st := m.statusFor(lib.ID)
	if !force && st.syncing {
		m.attachSyncToColumns(colLibrary, lib.ID, st)
		return nil
	}
	id := m.allocLoadID()
	ctx, cancel := context.WithCancel(m.ctx)
	st.beginSync(id, cancel)
	m.attachSyncToColumns(colLibrary, lib.ID, st)

	opts := catalog.FetchOptions{
		Force:      force,
		CountCheck: countCheck,
		OnProgress: func(loaded, total int) {
			select {
			case m.progressCh <- progressMsg{libID: lib.ID, loadID: id, loaded: loaded, total: total}:
			default:
			}
		},
	}
	cmds := []tea.Cmd{
		fetchLibraryItemsCmd(m.catalog, ctx, lib, id, opts),
		showSpinnerCmd(id),
	}
	if cmd := m.ensureProgressListener(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func (m *Model) loadPlaylists(force bool) tea.Cmd {
	st := m.statusFor(playlistsLibraryID)
	if !force && st.syncing {
		m.attachSyncToColumns(colPlaylists, "", st)
		return nil
	}
	id := m.allocLoadID()
	ctx, cancel := context.WithCancel(m.ctx)
	st.beginSync(id, cancel)
	m.attachSyncToColumns(colPlaylists, "", st)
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
		return m.loadLibrary(c.library, force, false)
	case colPlaylists:
		return m.loadPlaylists(force)
	}
	id := m.allocLoadID()
	ctx, cancel := context.WithCancel(m.ctx)
	c.beginLoad(id, cancel)
	return tea.Batch(
		fetchColumnCmd(m.catalog, ctx, c.kind, c.id, id, force),
		showSpinnerCmd(id),
	)
}

func (m *Model) syncAllLibraries(force, countCheck bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, lib := range m.libraries {
		cmds = append(cmds, m.loadLibrary(lib, force, countCheck))
	}
	if m.opts.HasPlaylists {
		cmds = append(cmds, m.loadPlaylists(force))
	}
	return tea.Batch(cmds...)
}

func (m *Model) ensureProgressListener() tea.Cmd {
	if m.cancelProgress != nil {
		return nil
	}
	m.progressCtx, m.cancelProgress = context.WithCancel(m.ctx)
	return waitProgressCmd(m.progressCtx, m.progressCh)
}

func (m *Model) stopProgressListener() {
	if m.cancelProgress != nil {
		m.cancelProgress()
		m.progressCtx = nil
		m.cancelProgress = nil
	}
}

func (m *Model) anyLibrarySyncing() bool {
	for id, st := range m.libraryStatus {
		if id != playlistsLibraryID && st.syncing {
			return true
		}
	}
	return false
}

// ----------------------------------------------------------------------------
// Load & mutation message handlers
// ----------------------------------------------------------------------------

func (m *Model) handleProgress(msg progressMsg) tea.Cmd {
	if st := m.libraryStatus[msg.libID]; st != nil && st.syncing && st.loadID == msg.loadID {
		st.loaded = msg.loaded
		st.total = msg.total
	}
	for _, c := range m.columns {
		if c.kind == colLibrary && c.id == msg.libID && c.loading && c.loadID == msg.loadID {
			c.loaded = msg.loaded
			c.total = msg.total
		}
	}
	if m.anyLibrarySyncing() && m.progressCtx != nil {
		return waitProgressCmd(m.progressCtx, m.progressCh)
	}
	m.stopProgressListener()
	return nil
}

func (m *Model) handleLibrariesLoaded(msg librariesLoadedMsg) tea.Cmd {
	root := m.libraryColumn()
	if root == nil || root.loadID != msg.loadID {
		return nil
	}
	root.finishLoad(msg.err)
	forceAll := m.refreshAllPending
	m.refreshAllPending = false
	if msg.err != nil {
		return m.notifyError("Loading libraries", msg.err)
	}
	m.setLibraries(msg.libs)
	// Update cached Library structs on any open library column so subsequent
	// refreshes carry the latest UpdatedAt version.
	for _, c := range m.columns {
		if c.kind == colLibrary {
			if lib := m.findLibrary(c.id); lib != nil {
				c.library = *lib
			}
		}
	}
	m.pruneRemovedLibraries()
	m.pruneNavigation()
	for _, lib := range msg.libs {
		if items, ok := m.catalog.CachedLibraryItems(lib.ID); ok {
			m.seedLibraryStatus(lib.ID, len(items))
			m.searchIndex.ReplaceLibrary(lib.ID, items)
		}
	}
	return m.syncAllLibraries(forceAll, !forceAll)
}

func (m *Model) handleLibraryLoaded(msg libraryLoadedMsg) tea.Cmd {
	st := m.libraryStatus[msg.libID]
	if st == nil || st.loadID != msg.loadID {
		return nil
	}
	st.finishSync(len(msg.items), msg.err)
	if !m.anyLibrarySyncing() {
		m.stopProgressListener()
	}

	if msg.err != nil {
		for _, c := range m.columns {
			if c.kind == colLibrary && c.id == msg.libID && c.loadID == msg.loadID {
				c.finishLoad(msg.err)
			}
		}
		if p := m.pendingSelect; p != nil && p.libID == msg.libID {
			m.pendingSelect = nil
		}
		return m.notifyError("Loading "+m.libraryName(msg.libID), msg.err)
	}

	m.searchIndex.ReplaceLibrary(msg.libID, msg.items)
	if m.overlay == overlaySearch {
		m.refreshSearch()
	}
	for _, c := range m.columns {
		if c.kind == colLibrary && c.id == msg.libID {
			if c.loadID == msg.loadID {
				c.finishLoad(nil)
			}
			c.replaceItems(msg.items)
		}
	}
	m.pruneNavigation()
	return m.completePendingSelect(msg.libID)
}

func (m *Model) handleColumnLoaded(msg columnLoadedMsg) tea.Cmd {
	col := m.findColumn(msg.kind, msg.id, msg.loadID)
	if col == nil {
		return nil
	}
	col.finishLoad(msg.err)
	if msg.err != nil {
		return m.notifyError("Loading "+col.title, msg.err)
	}
	col.replaceItems(msg.items)
	if msg.kind == colSeasons {
		m.pruneNavigation()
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
		for _, c := range m.columns {
			if c.kind == colPlaylists && c.loadID == msg.loadID {
				c.finishLoad(msg.err)
			}
		}
		return m.notifyError("Loading playlists", msg.err)
	}
	for _, c := range m.columns {
		if c.kind == colPlaylists {
			if c.loadID == msg.loadID {
				c.finishLoad(nil)
			}
			c.replaceItems(media.ListItems(msg.items))
		}
	}
	m.pruneNavigation()
	return nil
}

func (m *Model) handleWatched(msg watchedMsg) tea.Cmd {
	delete(m.pending, msg.pendingKey)
	if msg.err != nil {
		var cmds []tea.Cmd
		cmds = append(cmds, m.notifyError("Update failed", msg.err))
		if top := m.topColumn(); top != nil && top.kind != colLibraries {
			cmds = append(cmds, m.loadColumn(top, true))
		}
		return tea.Batch(cmds...)
	}
	m.refreshOpenColumnsFromCache()
	text := "Marked unwatched: " + msg.item.Title
	if msg.played {
		text = "Marked watched: " + msg.item.Title
	}
	return m.notify(noticeSuccess, text)
}

func (m *Model) handlePlaylistAction(msg playlistActionMsg) tea.Cmd {
	delete(m.pending, msg.pendingKey)
	var cmds []tea.Cmd
	if m.opts.HasPlaylists {
		cmds = append(cmds, m.loadPlaylists(true))
	}
	if msg.playlistID != "" && !msg.deleted {
		for _, c := range m.columns {
			if c.kind == colPlaylistItems && c.id == msg.playlistID {
				cmds = append(cmds, m.loadColumn(c, true))
			}
		}
	}
	if msg.err != nil {
		cmds = append(cmds, m.notifyError("Update failed", msg.err))
		return tea.Batch(cmds...)
	}
	if msg.deleted {
		if top := m.topColumn(); top != nil && top.kind == colPlaylistItems && top.id == msg.playlistID {
			cmds = append(cmds, m.handleBack())
		}
	}
	cmds = append(cmds, m.notify(noticeSuccess, msg.successText))
	return tea.Batch(cmds...)
}

func (m *Model) handlePlayback(msg playbackMsg) tea.Cmd {
	delete(m.pending, msg.pendingKey)
	if msg.err != nil {
		return m.notifyError("Starting playback", msg.err)
	}
	return m.notify(noticeSuccess, "Launched: "+msg.title)
}

// refreshOpenColumnsFromCache re-reads every open column from the local cache
// (used after SetWatched patches items and parent unwatched counts).
func (m *Model) refreshOpenColumnsFromCache() {
	for _, c := range m.columns {
		switch c.kind {
		case colLibrary:
			if items, ok := m.catalog.CachedLibraryItems(c.id); ok {
				c.replaceItems(items)
				m.searchIndex.ReplaceLibrary(c.id, items)
			}
		case colSeasons:
			if items, ok := m.catalog.CachedSeasons(c.id); ok {
				c.replaceItems(media.ListItems(items))
			}
		case colEpisodes:
			if items, ok := m.catalog.CachedEpisodes(c.id); ok {
				c.replaceItems(media.ListItems(items))
			}
		case colPlaylistItems:
			if items, ok := m.catalog.CachedPlaylistItems(c.id); ok {
				c.replaceItems(media.ListItems(items))
			}
		}
	}
	if m.overlay == overlaySearch {
		m.refreshSearch()
	}
}

// ----------------------------------------------------------------------------
// Spinner & inspector helpers
// ----------------------------------------------------------------------------

func (m *Model) revealSpinner(loadID uint64) {
	for _, st := range m.libraryStatus {
		if st.syncing && st.loadID == loadID {
			st.showSpinner = true
		}
	}
	for _, c := range m.columns {
		if c.loading && c.loadID == loadID {
			c.showSpinner = true
		}
	}
}

func (m *Model) animating() bool {
	if len(m.pending) > 0 {
		return true
	}
	for _, st := range m.libraryStatus {
		if st.syncing && st.showSpinner {
			return true
		}
	}
	for _, c := range m.columns {
		if c.loading && c.showSpinner {
			return true
		}
	}
	return false
}

func (m *Model) activeSyncCount() int {
	n := 0
	for _, st := range m.libraryStatus {
		if st.syncing && st.showSpinner {
			n++
		}
	}
	return n
}

func (m *Model) updateInspector() {
	if col := m.topColumn(); col != nil {
		m.inspector.item = m.withSummary(col.selectedItem())
	} else {
		m.inspector.item = nil
	}
}

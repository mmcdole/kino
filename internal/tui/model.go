package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

// Catalog is the collection data the TUI browses and changes. The TUI has no
// cache or backend access: all data reaches the model through a scoped result.
type Catalog interface {
	Load(context.Context, catalog.Collection, catalog.Policy) (catalog.State, error)
	Updates(context.Context) ([]catalog.State, error)
	SetWatched(context.Context, media.Item, string, bool) (catalog.WriteResult, error)
	CreatePlaylist(context.Context, string, string) (catalog.WriteResult, error)
	AddToPlaylist(context.Context, string, string) (catalog.WriteResult, error)
	RemoveFromPlaylist(context.Context, string, string) (catalog.WriteResult, error)
	DeletePlaylist(context.Context, string) (catalog.WriteResult, error)
	CheckPlaylists(context.Context, string) ([]*media.Playlist, map[string]bool, error)
	Summary(context.Context, string) (string, error)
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
// Only one is open at a time; key routing, message routing and drawing all
// switch on this one field.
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

// outcome is what an overlay reports after handling input. Overlays never
// close themselves; the model decides what is on screen.
type outcome uint8

const (
	outcomeContinue outcome = iota // keep the overlay open
	outcomeSubmit                  // the user confirmed
	outcomeCancel                  // the user dismissed the overlay
)

// Model is the Bubble Tea model for the whole application.
type Model struct {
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

	libraries     []media.Library
	libraryStates map[string]collectionFeedback
	collections   map[string]catalog.State
	indicators    map[string]uint64 // key → server attempt whose spinner is due
	requests      *requests

	notice        notice
	noticeSeq     int
	pendingSelect *pendingSelect
	confirmDelete *media.Playlist // the playlist overlayConfirmDelete asks about

	summaries     map[string]string // fetched synopses by item ID; "" when it has none
	summaryWanted string            // the inspected item whose synopsis is due
	summarySeq    uint64
}

func New(ctx context.Context, cat Catalog, playback Playback, opts Options) *Model {
	libraryStates := make(map[string]collectionFeedback)
	m := &Model{
		catalog: cat, playback: playback, searchIndex: search.NewIndex(), opts: opts,
		inspector:     inspector{libraryStates: libraryStates},
		searchModal:   newSearchModal(),
		playlistModal: newPlaylistModal(),
		inputModal:    newInputModal(),
		libraryStates: libraryStates,
		requests:      newRequests(ctx),
		collections:   make(map[string]catalog.State),
		indicators:    make(map[string]uint64),
		summaries:     make(map[string]string),
	}
	root := catalog.Libraries()
	col := newListColumn("Libraries", columnConfig{})
	col.collection = root
	col.feedback = collectionFeedback{Pending: true}
	col.libraryStates = libraryStates
	col.showWatchStatus = opts.ShowWatchStatus
	col.showLibraryCounts = opts.ShowLibraryCounts
	m.columns = []*listColumn{col}
	return m
}

// LoggedOut reports whether the session ended via an explicit sign-out.
func (m *Model) LoggedOut() bool { return m.loggedOut }

func (m *Model) topColumn() *listColumn {
	if len(m.columns) == 0 {
		return nil
	}
	return m.columns[len(m.columns)-1]
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		listen(m.catalog, m.requests.ctx),
		m.loadCollection(catalog.Libraries(), catalog.Revalidate, false),
	)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	m.updateInspector()
	cmd = tea.Batch(cmd, m.wantSummary())
	// The spinner only ticks while something on screen animates, so an idle
	// window does not redraw.
	if !m.ticking && m.animating() {
		m.ticking = true
		cmd = tea.Batch(cmd, tick())
	}
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	if m.loggingOut {
		if result, ok := msg.(logoutCompleteMsg); ok {
			if result.Error != nil {
				m.loggingOut = false
				m.overlay = overlayNone
				return m.notifyError("Logout failed", result.Error)
			}
			m.loggedOut = true
			m.requests.cancel()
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
	case statesMsg:
		var cmds []tea.Cmd
		for _, st := range msg {
			cmds = append(cmds, m.applyState(st))
		}
		return tea.Batch(append(cmds, listen(m.catalog, m.requests.ctx))...)
	case loadDoneMsg:
		return m.handleLoadDone(msg)
	case actionMsg:
		return m.handleAction(msg)
	case playlistModalDataMsg:
		if !m.requests.owns(msg.Request) {
			return nil
		}
		m.requests.finish(msg.Request)
		if msg.Err != nil {
			m.overlay = overlayNone
			return m.notifyError("Loading playlists", msg.Err)
		}
		m.playlistModal.open(msg.Playlists, msg.Contains, &msg.Item)
		m.playlistModal.setWidth(m.width)
		return nil
	case clearNoticeMsg:
		m.expireNotice(msg.Seq)
		return nil
	case showLoadingMsg:
		if st := m.collections[msg.Key]; st.Fetching && st.Attempt == msg.Attempt {
			m.indicators[msg.Key] = msg.Attempt
			m.updateCollectionFeedback(st.Collection)
		}
		return nil
	case summaryDebounceMsg:
		return m.startSummary(msg)
	case summaryMsg:
		m.finishSummary(msg)
		return nil
	}
	// Bubble Tea text-input cursor messages belong to the open overlay too.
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

// animating reports whether any spinner is on screen.
func (m *Model) animating() bool {
	for key := range m.indicators {
		if m.showsActivity(m.collections[key]) {
			return true
		}
	}
	return m.pendingActions() > 0
}

// pendingActions counts writes and playback launches awaiting a result.
func (m *Model) pendingActions() int {
	n := 0
	for _, req := range m.requests.active {
		if req.action {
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

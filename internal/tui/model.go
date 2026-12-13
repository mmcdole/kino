// Package tui implements Kino's interactive terminal browser.
package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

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

	catalog     *catalog.Catalog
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

	// pending tracks in-flight mutations and playback launches by target key.
	pending       map[string]bool
	modalSeq      uint64
	cancelModal   context.CancelFunc
	notice        notice
	noticeSeq     int
	confirmDelete *media.Playlist

	summaries     map[string]string // fetched synopses by item ID; "" when none
	summaryWanted string
	summarySeq    uint64
	cancelSummary context.CancelFunc
}

// New opens the browser with any cached libraries ready for the first render.
func New(ctx context.Context, cat *catalog.Catalog, playback Playback, opts Options) *Model {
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
	}
	if pls, ok := cat.CachedPlaylists(); ok {
		m.seedLibraryStatus(playlistsLibraryID, len(pls))
	}
	return m
}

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

// LoggedOut reports whether the session ended via an explicit sign-out.
func (m *Model) LoggedOut() bool { return m.loggedOut }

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
		m.playlistModal.open(msg.playlists, msg.contains, msg.item)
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
	cmds := []tea.Cmd{m.loadPlaylists(true)}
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

func (m *Model) updateInspector() {
	if col := m.topColumn(); col != nil {
		m.inspector.item = m.withSummary(col.selectedItem())
	} else {
		m.inspector.item = nil
	}
}

// Playback opens a media item in an external player starting at offset at.
type Playback interface {
	Play(ctx context.Context, item media.Item, at time.Duration) error
}

// Options configures the TUI's display preferences and optional logout hook.
type Options struct {
	ShowWatchStatus   bool
	ShowLibraryCounts bool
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

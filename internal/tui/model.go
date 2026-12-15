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

// Playback opens a media item in an external player at the requested offset.
type Playback interface {
	Play(ctx context.Context, item media.Item, at time.Duration) error
}

// Options configures the TUI's display preferences and optional logout hook.
type Options struct {
	ShowWatchStatus   bool
	ShowLibraryCounts bool
	Logout            func() error // clears credentials on sign-out; optional
}

// Model holds the browser state shared across Bubble Tea updates.
type Model struct {
	ctx      context.Context
	cancel   context.CancelFunc
	catalog  *catalog.Catalog
	playback Playback
	opts     Options

	libraries         []media.Library
	libraryStatus     map[string]*libraryStatus
	searchIndex       *search.Index
	nextLoadID        uint64
	refreshAllPending bool // R forces a full refresh after the library list arrives

	ready         bool
	width, height int
	layout        columnLayout
	columns       []*listColumn
	inspector     inspector
	showInspector bool
	showBorders   bool
	helpPage      int
	spinnerFrame  int
	ticking       bool // a spinner tick is scheduled

	overlay       overlay
	searchModal   searchModal
	sortModal     sortModal
	playlistModal playlistModal
	inputModal    inputModal
	confirmDelete *media.Playlist

	membershipSeq     uint64
	cancelMemberships context.CancelFunc

	summaryWanted string
	summarySeq    uint64
	cancelSummary context.CancelFunc

	footer footer

	pending    map[string]bool // in-flight mutations and playback launches by target key
	loggingOut bool
	loggedOut  bool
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

// New opens the browser with any cached libraries ready for the first render.
func New(ctx context.Context, cat *catalog.Catalog, playback Playback, opts Options) *Model {
	ctx, cancel := context.WithCancel(ctx)
	statuses := make(map[string]*libraryStatus)
	m := &Model{
		showBorders:   theme.borders,
		ctx:           ctx,
		cancel:        cancel,
		catalog:       cat,
		playback:      playback,
		opts:          opts,
		libraryStatus: statuses,
		searchIndex:   search.NewIndex(),
		inspector:     inspector{libraryStatus: statuses, summaries: make(map[string]string)},
		searchModal:   newSearchModal(),
		playlistModal: newPlaylistModal(),
		inputModal:    newInputModal(),
		pending:       make(map[string]bool),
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
	return m.loadLibraries(forcedLoad)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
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
				return m.footer.report("Logout failed", result.err)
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
	case clearRefreshMsg:
		if msg.state.loadID == msg.loadID {
			msg.state.mode = normalLoad
		}
		return nil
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
	case playlistMembershipsMsg:
		if msg.seq != m.membershipSeq {
			return nil
		}
		if m.cancelMemberships != nil {
			m.cancelMemberships()
			m.cancelMemberships = nil
		}
		if msg.err != nil {
			m.overlay = overlayNone
			return m.footer.report("Loading playlists", msg.err)
		}
		m.playlistModal.open(msg.memberships, msg.item)
		m.playlistModal.setWidth(m.width)
		return nil
	case clearNoticeMsg:
		m.footer.expire(msg.Seq)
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
		cmds = append(cmds, m.footer.report("Update failed", msg.err))
		if top := m.topColumn(); top != nil && top.kind != colLibraries {
			cmds = append(cmds, m.loadColumn(top, forcedLoad))
		}
		return tea.Batch(cmds...)
	}
	m.refreshOpenColumnsFromCache()
	text := "Marked unwatched: " + msg.item.Title
	if msg.played {
		text = "Marked watched: " + msg.item.Title
	}
	return m.footer.show(noticeSuccess, text)
}

func (m *Model) handlePlaylistAction(msg playlistActionMsg) tea.Cmd {
	delete(m.pending, msg.pendingKey)
	cmds := []tea.Cmd{m.loadPlaylists(forcedLoad)}
	if msg.playlistID != "" && !msg.deleted {
		for _, c := range m.columns {
			if c.kind == colPlaylistItems && c.id == msg.playlistID {
				cmds = append(cmds, m.loadColumn(c, forcedLoad))
			}
		}
	}
	if msg.err != nil {
		cmds = append(cmds, m.footer.report("Update failed", msg.err))
		return tea.Batch(cmds...)
	}
	if msg.deleted {
		if top := m.topColumn(); top != nil && top.kind == colPlaylistItems && top.id == msg.playlistID {
			cmds = append(cmds, m.handleBack())
		}
	}
	cmds = append(cmds, m.footer.show(noticeSuccess, msg.successText))
	return tea.Batch(cmds...)
}

func (m *Model) handlePlayback(msg playbackMsg) tea.Cmd {
	delete(m.pending, msg.pendingKey)
	if msg.err != nil {
		return m.footer.report("Starting playback", msg.err)
	}
	return m.footer.show(noticeSuccess, "Launched: "+msg.title)
}

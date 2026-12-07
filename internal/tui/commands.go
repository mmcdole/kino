package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

const loadingIndicatorDelay = 200 * time.Millisecond

// ----------------------------------------------------------------------------
// Bubble Tea messages
// ----------------------------------------------------------------------------

type librariesLoadedMsg struct {
	loadID uint64
	libs   []media.Library
	err    error
}

type libraryLoadedMsg struct {
	libID  string
	loadID uint64
	items  []media.ListItem
	err    error
}

type columnLoadedMsg struct {
	kind   columnKind
	id     string
	loadID uint64
	items  []media.ListItem
	err    error
}

type playlistsLoadedMsg struct {
	loadID uint64
	items  []*media.Playlist
	err    error
}

type progressMsg struct {
	libID  string
	loadID uint64
	loaded int
	total  int
}

type watchedMsg struct {
	pendingKey string
	item       media.Item
	played     bool
	err        error
}

type playlistActionMsg struct {
	pendingKey  string
	playlistID  string
	deleted     bool
	successText string
	err         error
}

type playbackMsg struct {
	pendingKey string
	title      string
	err        error
}

type playlistModalDataMsg struct {
	seq       uint64
	playlists []*media.Playlist
	contains  map[string]bool
	item      media.Item
	err       error
}

type tickMsg struct{}
type showSpinnerMsg struct{ loadID uint64 }
type logoutCompleteMsg struct{ err error }

// ----------------------------------------------------------------------------
// Read & timer commands
// ----------------------------------------------------------------------------

func fetchLibrariesCmd(cat Catalog, ctx context.Context, loadID uint64, force bool) tea.Cmd {
	return func() tea.Msg {
		libs, err := cat.Libraries(ctx, force)
		return librariesLoadedMsg{loadID: loadID, libs: libs, err: err}
	}
}

func fetchLibraryItemsCmd(cat Catalog, ctx context.Context, lib media.Library, loadID uint64, opts catalog.FetchOptions) tea.Cmd {
	return func() tea.Msg {
		items, err := cat.LibraryItems(ctx, lib, opts)
		return libraryLoadedMsg{libID: lib.ID, loadID: loadID, items: items, err: err}
	}
}

func fetchColumnCmd(cat Catalog, ctx context.Context, kind columnKind, id string, loadID uint64, force bool) tea.Cmd {
	return func() tea.Msg {
		var (
			items []media.ListItem
			err   error
		)
		switch kind {
		case colSeasons:
			v, e := cat.Seasons(ctx, id, force)
			items, err = media.ListItems(v), e
		case colEpisodes:
			v, e := cat.Episodes(ctx, id, force)
			items, err = media.ListItems(v), e
		case colPlaylistItems:
			v, e := cat.PlaylistItems(ctx, id, force)
			items, err = media.ListItems(v), e
		}
		return columnLoadedMsg{kind: kind, id: id, loadID: loadID, items: items, err: err}
	}
}

func fetchPlaylistsCmd(cat Catalog, ctx context.Context, loadID uint64, force bool) tea.Cmd {
	return func() tea.Msg {
		items, err := cat.Playlists(ctx, force)
		return playlistsLoadedMsg{loadID: loadID, items: items, err: err}
	}
}

func waitProgressCmd(ctx context.Context, ch <-chan progressMsg) tea.Cmd {
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case msg := <-ch:
			return msg
		case <-ctx.Done():
			return nil
		}
	}
}

func showSpinnerCmd(loadID uint64) tea.Cmd {
	return tea.Tick(loadingIndicatorDelay, func(time.Time) tea.Msg {
		return showSpinnerMsg{loadID: loadID}
	})
}

func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func logoutCmd(logout func() error) tea.Cmd {
	return func() tea.Msg {
		if logout == nil {
			return logoutCompleteMsg{}
		}
		return logoutCompleteMsg{err: logout()}
	}
}

// ----------------------------------------------------------------------------
// Mutation & playback starters
// ----------------------------------------------------------------------------

func (m *Model) beginSetWatched(item media.Item, played bool) tea.Cmd {
	key := "watch:" + item.ID
	if m.pending[key] {
		return m.notify(noticeInfo, "Already updating — waiting for the server")
	}
	m.pending[key] = true
	cat, ctx := m.catalog, m.ctx
	return func() tea.Msg {
		err := cat.SetWatched(ctx, item, played)
		return watchedMsg{pendingKey: key, item: item, played: played, err: err}
	}
}

func (m *Model) beginPlaylistAction(key, playlistID string, deleted bool, successText string, fn func(context.Context) error) tea.Cmd {
	if m.pending[key] {
		return m.notify(noticeInfo, "Already updating — waiting for the server")
	}
	m.pending[key] = true
	ctx := m.ctx
	return func() tea.Msg {
		err := fn(ctx)
		return playlistActionMsg{
			pendingKey:  key,
			playlistID:  playlistID,
			deleted:     deleted,
			successText: successText,
			err:         err,
		}
	}
}

func (m *Model) beginCreatePlaylist(title, itemID string) tea.Cmd {
	cat := m.catalog
	return m.beginPlaylistAction("playlist:create:"+title, "", false, "Created playlist: "+title, func(ctx context.Context) error {
		return cat.CreatePlaylist(ctx, title, itemID)
	})
}

func (m *Model) beginAddToPlaylist(playlistID, itemID string) tea.Cmd {
	cat := m.catalog
	return m.beginPlaylistAction("playlist:"+playlistID+":"+itemID, playlistID, false, "Playlist updated", func(ctx context.Context) error {
		return cat.AddToPlaylist(ctx, playlistID, itemID)
	})
}

func (m *Model) beginRemoveFromPlaylist(playlistID, itemID string) tea.Cmd {
	cat := m.catalog
	return m.beginPlaylistAction("playlist:"+playlistID+":"+itemID, playlistID, false, "Playlist updated", func(ctx context.Context) error {
		return cat.RemoveFromPlaylist(ctx, playlistID, itemID)
	})
}

func (m *Model) beginDeletePlaylist(playlistID string) tea.Cmd {
	cat := m.catalog
	return m.beginPlaylistAction("playlist:delete:"+playlistID, playlistID, true, "Playlist deleted", func(ctx context.Context) error {
		return cat.DeletePlaylist(ctx, playlistID)
	})
}

func (m *Model) beginPlayback(item media.Item, at time.Duration) tea.Cmd {
	key := "play:" + item.ID
	if m.pending[key] {
		return nil
	}
	m.pending[key] = true
	playback, ctx := m.playback, m.ctx
	return tea.Batch(
		m.notify(noticeInfo, "Launching: "+item.Title),
		func() tea.Msg {
			err := playback.Play(ctx, item, at)
			return playbackMsg{pendingKey: key, title: item.Title, err: err}
		},
	)
}

func (m *Model) beginCheckPlaylists(item media.Item) tea.Cmd {
	if m.cancelModal != nil {
		m.cancelModal()
	}
	m.modalSeq++
	seq := m.modalSeq
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelModal = cancel
	cat := m.catalog
	return func() tea.Msg {
		pls, contains, err := cat.CheckPlaylists(ctx, item.ID)
		return playlistModalDataMsg{seq: seq, playlists: pls, contains: contains, item: item, err: err}
	}
}

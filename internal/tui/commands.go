package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// loadCmd asks the catalog to load a collection. Its content and
// progress arrive through the catalog's published state; the result message
// carries only what the request itself needs to report.
func loadCmd(svc Catalog, req request, policy catalog.Policy) tea.Cmd {
	return func() tea.Msg {
		res, err := svc.Load(req.ctx, req.collection, policy)
		return loadDoneMsg{Request: req, Warning: res.Warning, Err: err}
	}
}

// listen waits for the catalog's next published states.
func listen(svc Catalog, ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		states, err := svc.Updates(ctx)
		if err != nil {
			return nil
		}
		return statesMsg(states)
	}
}

// writeCmd applies a write to the server and reconciles the cache.
func writeCmd(req request, successText, deletedPlaylist string, fn func(context.Context) (catalog.WriteResult, error)) tea.Cmd {
	return func() tea.Msg {
		res, err := fn(req.ctx)
		return actionMsg{
			Request:         req,
			Write:           res,
			SuccessText:     successText,
			DeletedPlaylist: deletedPlaylist,
			Err:             err,
		}
	}
}

// playCmd resolves an item's stream and hands it to the player.
func playCmd(svc Playback, req request, item media.Item, resume bool) tea.Cmd {
	return func() tea.Msg {
		var err error
		if resume {
			err = svc.Resume(req.ctx, item)
		} else {
			err = svc.Play(req.ctx, item)
		}
		return actionMsg{Request: req, Item: item, Playback: true, Err: err}
	}
}

// checkPlaylistsCmd loads the playlists and which of them contain item.
func checkPlaylistsCmd(svc Catalog, req request, item media.Item) tea.Cmd {
	return func() tea.Msg {
		playlists, contains, err := svc.CheckPlaylists(req.ctx, item.ID)
		return playlistModalDataMsg{Request: req, Playlists: playlists, Contains: contains, Item: item, Err: err}
	}
}

// tick advances spinner animation by one frame.
func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

// logoutCmd ends the signed-in session.
func logoutCmd(session Session) tea.Cmd {
	return func() tea.Msg { return logoutCompleteMsg{Error: session.Logout()} }
}

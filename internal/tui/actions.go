package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// beginWrite starts one remote write under owner so duplicate keypresses on
// the same target cannot reorder; writes to different targets stay independent.
func (m *Model) beginWrite(owner, successText, deletedPlaylist string, fn func(context.Context) (catalog.WriteResult, error)) tea.Cmd {
	if _, pending := m.requests.active[owner]; pending {
		return m.notify(noticeInfo, "Already updating — waiting for the server")
	}
	req := m.requests.beginAction(owner)
	return writeCmd(req, successText, deletedPlaylist, fn)
}

func (m *Model) beginSetWatched(item media.Item, libraryID string, played bool) tea.Cmd {
	text := "Marked unwatched: " + item.Title
	if played {
		text = "Marked watched: " + item.Title
	}
	return m.beginWrite("write:watch:"+item.ID, text, "", func(ctx context.Context) (catalog.WriteResult, error) {
		return m.catalog.SetWatched(ctx, item, libraryID, played)
	})
}

func (m *Model) beginCreatePlaylist(title, itemID string) tea.Cmd {
	return m.beginWrite("write:create:"+title, "Created playlist: "+title, "", func(ctx context.Context) (catalog.WriteResult, error) {
		return m.catalog.CreatePlaylist(ctx, title, itemID)
	})
}

func (m *Model) beginAddToPlaylist(playlistID, itemID string) tea.Cmd {
	return m.beginWrite("write:playlist:"+playlistID+":"+itemID, "Playlist updated", "", func(ctx context.Context) (catalog.WriteResult, error) {
		return m.catalog.AddToPlaylist(ctx, playlistID, itemID)
	})
}

func (m *Model) beginRemoveFromPlaylist(playlistID, itemID string) tea.Cmd {
	return m.beginWrite("write:playlist:"+playlistID+":"+itemID, "Playlist updated", "", func(ctx context.Context) (catalog.WriteResult, error) {
		return m.catalog.RemoveFromPlaylist(ctx, playlistID, itemID)
	})
}

func (m *Model) beginDeletePlaylist(playlistID string) tea.Cmd {
	return m.beginWrite("write:playlist:"+playlistID, "Playlist deleted", playlistID, func(ctx context.Context) (catalog.WriteResult, error) {
		return m.catalog.DeletePlaylist(ctx, playlistID)
	})
}

func (m *Model) beginPlayback(item media.Item, at time.Duration) tea.Cmd {
	owner := "playback:" + item.ID
	if _, pending := m.requests.active[owner]; pending {
		return nil
	}
	req := m.requests.beginAction(owner)
	return tea.Batch(
		m.notify(noticeInfo, "Launching: "+item.Title),
		playCmd(m.playback, req, item, at),
	)
}

func (m *Model) handleAction(msg actionMsg) tea.Cmd {
	if !m.requests.owns(msg.Request) {
		return nil
	}
	m.requests.finish(msg.Request)
	if msg.Playback {
		if msg.Err != nil {
			return m.notifyError("Starting playback", msg.Err)
		}
		return m.notify(noticeSuccess, "Launched: "+msg.Item.Title)
	}
	var cmds []tea.Cmd
	for _, col := range msg.Write.Revalidate {
		if col.LibraryID != "" && m.findLibrary(col.LibraryID) == nil {
			continue
		}
		visible := false
		for _, c := range m.columns {
			if c.collection.Key() == col.Key() {
				visible = true
				break
			}
		}
		if _, tracked := m.collections[col.Key()]; !tracked && !visible && col.Kind != catalog.KindPlaylists {
			continue
		}
		// Reconciled states arrive through Updates. Collections the write
		// may have changed on the server revalidate if anything shows them.
		background := libraryStateID(col) != ""
		if background || visible {
			cmds = append(cmds, m.loadCollection(col, catalog.Revalidate, background))
		}
	}

	if msg.Err != nil {
		cmds = append(cmds, m.notifyError("Update failed", msg.Err))
	} else {
		if msg.DeletedPlaylist != "" {
			if col, ok := m.topCollection(); ok && col.Kind == catalog.KindPlaylistItems && col.ID == msg.DeletedPlaylist {
				cmds = append(cmds, m.handleBack())
			}
		}
		cmds = append(cmds, m.notify(noticeSuccess, msg.SuccessText))
		if msg.Write.Warning != nil {
			cmds = append(cmds, m.notifyError("Server updated; local cache needs refresh", msg.Write.Warning))
		}
	}
	return tea.Batch(cmds...)
}

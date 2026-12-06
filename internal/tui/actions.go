package tui

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// mutationOwner identifies what a write changes. Adding and removing the same
// item in a playlist share an owner so they cannot be reordered; writes to
// different items are independent, and the catalog serializes them.
func mutationOwner(change catalog.Mutation) string {
	switch change.Kind {
	case catalog.MutationWatch:
		return "mutation:watch:" + change.ItemID
	case catalog.MutationCreatePlaylist:
		return "mutation:create:" + change.Title
	case catalog.MutationDeletePlaylist:
		return "mutation:playlist:" + change.PlaylistID
	default:
		return "mutation:playlist:" + change.PlaylistID + ":" + change.ItemID
	}
}

func (m *Model) beginMutation(change catalog.Mutation) tea.Cmd {
	owner := mutationOwner(change)
	// A second keypress cannot reorder two writes to the same item. Keep the
	// first operation pending until its result, rather than launching duplicates.
	if _, pending := m.requests.active[owner]; pending {
		return m.notify(noticeInfo, "Already updating — waiting for the server")
	}
	req := m.requests.beginAction(owner)
	return mutateCmd(m.catalog, req, change)
}

func (m *Model) beginPlayback(item media.Item, resume bool) tea.Cmd {
	owner := "playback:" + item.ID
	if _, pending := m.requests.active[owner]; pending {
		return nil
	}
	req := m.requests.beginAction(owner)
	return tea.Batch(
		m.notify(noticeInfo, "Launching: "+item.Title),
		playCmd(m.playback, req, item, resume),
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
	change := msg.Change
	var cmds []tea.Cmd
	for _, r := range change.Collections {
		if r.LibraryID != "" && m.findLibrary(r.LibraryID) == nil {
			continue
		}
		visible := false
		for _, col := range m.columns {
			if col.collection.Key() == r.Key() {
				visible = true
				break
			}
		}
		if _, tracked := m.collections[r.Key()]; !tracked && !visible && r.Kind != catalog.KindPlaylists {
			continue
		}
		// Reconciled snapshots arrive as published state. Collections the write
		// may have changed on the server revalidate if anything shows them.
		background := libraryStateID(r) != ""
		if background || visible {
			cmds = append(cmds, m.loadCollection(r, catalog.Revalidate, background))
		}
	}

	if change.Applied && change.Mutation.Kind == catalog.MutationDeletePlaylist {
		if r, ok := m.topCollection(); ok && r.Kind == catalog.KindPlaylistItems && r.ID == change.Mutation.PlaylistID {
			cmds = append(cmds, m.handleBack())
		}
	}
	if msg.Err != nil {
		cmds = append(cmds, m.notifyError("Update failed", msg.Err))
	} else {
		var text string
		switch change.Mutation.Kind {
		case catalog.MutationWatch:
			if change.Mutation.Played {
				text = "Marked watched: " + change.Mutation.Title
			} else {
				text = "Marked unwatched: " + change.Mutation.Title
			}
		case catalog.MutationCreatePlaylist:
			text = "Created playlist: " + change.Mutation.Title
		case catalog.MutationDeletePlaylist:
			text = "Playlist deleted"
		default:
			text = "Playlist updated"
		}
		cmds = append(cmds, m.notify(noticeSuccess, text))
		if change.Warning != nil {
			cmds = append(cmds, m.notifyError("Server updated; local cache needs refresh", change.Warning))
		}
	}
	return tea.Batch(cmds...)
}

package tui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

func testModel(t *testing.T) *Model {
	t.Helper()
	m := NewModel(context.Background(), nil, nil, nil, search.NewIndex(), Options{HasPlaylists: true})
	t.Cleanup(m.requests.cancel)
	m.libraries = []media.Library{{ID: "a", Name: "A", Type: media.LibraryMovie}, {ID: "b", Name: "B", Type: media.LibraryMovie}}
	m.libraryColumn().replaceItems(media.LibraryItems(m.allLibraryEntries()))
	return m
}

// state is a published collection state holding validated items.
func state(r catalog.Collection, revision uint64, ids ...string) catalog.State {
	st := catalog.State{Collection: r, Revision: revision, Known: true, Validated: true}
	for _, id := range ids {
		st.Items = append(st.Items, &media.Item{ID: id, Title: id})
	}
	return st
}

func updateModel(m *Model, msg tea.Msg) *Model { m.Update(msg); return m }

func publish(m *Model, states ...catalog.State) *Model {
	return updateModel(m, statesMsg(states))
}

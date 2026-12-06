package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

func TestMutationAdvancesPendingNavigation(t *testing.T) {
	m := testModel(t)
	mem := cache.NewMemory()
	backend := &browsingBackend{gate: make(chan struct{})}
	close(backend.gate)
	svc := catalog.New(context.Background(), backend, mem)
	defer svc.Close()
	m.catalog = svc
	r := catalog.LibraryCollection(m.libraries[0])
	m = await(t, m, svc, start(m.pushColumn(r, "A")))
	m.pendingSelect = &pendingSelect{key: r.Key(), id: "movie"}
	m = await(t, m, svc, start(m.beginMutation(catalog.Mutation{Kind: catalog.MutationWatch, ItemID: "movie", LibraryID: r.LibraryID, Played: true})))
	if !m.topColumn().SelectedMediaItem().IsPlayed {
		t.Fatal("mutation did not reach the open column")
	}
	if m.pendingSelect != nil {
		t.Fatal("mutation snapshot did not advance pending navigation")
	}
}

func TestUncertainMutationDoesNotRestoreRemovedLibrary(t *testing.T) {
	m := testModel(t)
	r := catalog.LibraryCollection(m.libraries[0])
	m.pushColumn(r, "A")
	write := m.requests.beginAction("mutation:watch:movie")
	root := catalog.Collection{Kind: catalog.Libraries}
	m = publish(m, catalog.State{Collection: root, Known: true, Snapshot: snapshot(root, 1)})
	m = updateModel(m, actionMsg{Request: write, Change: catalog.Change{Collections: []catalog.Collection{r}}, Err: media.ErrServerOffline})
	if _, ok := m.collections[r.Key()]; ok {
		t.Fatal("mutation recovery recreated a removed collection")
	}
	if _, ok := m.libraryStates[r.LibraryID]; ok {
		t.Fatal("mutation recovery recreated a removed library's feedback")
	}
}

func TestWatchCompletionAfterBackUpdatesParent(t *testing.T) {
	m := testModel(t)
	mem := cache.NewMemory()
	svc := catalog.New(context.Background(), &browsingBackend{}, mem)
	defer svc.Close()
	m.catalog = svc
	shows := catalog.Collection{Kind: catalog.Shows, ID: "a", LibraryID: "a"}
	seasons := catalog.Collection{Kind: catalog.Seasons, ID: "show", ShowID: "show", LibraryID: "a"}
	episodes := catalog.Collection{Kind: catalog.Episodes, ID: "season", ShowID: "show", LibraryID: "a"}
	for _, entry := range []struct {
		r    catalog.Collection
		item media.ListItem
	}{
		{shows, &media.Show{ID: "show", Title: "Show", EpisodeCount: 1, UnwatchedCount: 1}},
		{seasons, &media.Season{ID: "season", ShowID: "show", EpisodeCount: 1, UnwatchedCount: 1}},
		{episodes, &media.Item{ID: "episode", ShowID: "show", ParentID: "season"}},
	} {
		if err := mem.Save(entry.r.Key(), cache.Entry{Items: []media.ListItem{entry.item}, FetchedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		m = await(t, m, svc, start(m.pushColumn(entry.r, "Content")))
	}
	cmd := m.beginMutation(catalog.Mutation{Kind: catalog.MutationWatch, ItemID: "episode", ShowID: "show", SeasonID: "season", LibraryID: "a", Played: true})
	m.handleBack()
	m = await(t, m, svc, start(cmd))
	if m.topColumn().SelectedItem().(*media.Season).UnwatchedCount != 0 || m.columns[1].SelectedItem().(*media.Show).UnwatchedCount != 0 {
		t.Fatal("successful episode watch after Back leaves visible parent counts unchanged")
	}
}

func TestFilterKeepsInspectorOnSelectedItem(t *testing.T) {
	m := testModel(t)
	r := catalog.LibraryCollection(m.libraries[0])
	m.pushColumn(r, "A")
	m = publish(m, state(r, 1, "Alpha", "Beta"))
	m.inspector.SetSize(40, 20)
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("B")})
	if m.topColumn().SelectedItem().GetID() != "Beta" {
		t.Fatal("filter did not select Beta")
	}
	if !strings.Contains(m.inspector.View(), "Beta") {
		t.Fatal("selected Beta at cursor 0 but inspector still renders Alpha")
	}
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.inspector.View(), "Alpha") {
		t.Fatal("clearing the filter did not restore inspector selection")
	}
}

func TestSameRevisionDoesNotRebuildColumn(t *testing.T) {
	m := testModel(t)
	r := catalog.LibraryCollection(m.libraries[0])
	m.pushColumn(r, "A")
	m = publish(m, state(r, 2, "movie"))
	selected := m.topColumn().SelectedItem()
	m = publish(m, state(r, 2, "movie"))
	if m.topColumn().SelectedItem() != selected {
		t.Fatal("an unchanged revision rebuilt the column")
	}
	m.handleBack()
	m.pushColumn(r, "A")
	if !m.topColumn().HasContent() {
		t.Fatal("reopened column did not show the retained snapshot")
	}
}

func TestFailedMutationWithCacheWarningReportsFailure(t *testing.T) {
	m := testModel(t)
	req := m.requests.beginAction("mutation:playlist:p1")
	m.handleAction(actionMsg{
		Request: req,
		Change: catalog.Change{
			Mutation: catalog.Mutation{Kind: catalog.MutationDeletePlaylist, PlaylistID: "p1"},
			Warning:  errors.New("disk full"),
		},
		Err: errors.New("server offline"),
	})
	if strings.Contains(m.notice.Text, "Server updated") {
		t.Fatalf("failed mutation falsely claimed server updated: %q", m.notice.Text)
	}
	if !strings.Contains(m.notice.Text, "Update failed") {
		t.Fatalf("expected Update failed notice, got %q", m.notice.Text)
	}
}

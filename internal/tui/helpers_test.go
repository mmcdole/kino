package tui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

type stubBackend struct {
	libraries     []media.Library
	items         map[string][]media.ListItem
	seasons       map[string][]*media.Season
	episodes      map[string][]*media.Item
	playlists     []*media.Playlist
	playlistItems map[string][]media.ListItem
	showPlaylists bool
	summaries     map[string]string

	libCalls   atomic.Int32
	itemCalls  atomic.Int32
	watchCalls atomic.Int32
	added      []string
	removed    []string

	onItems     func(ctx context.Context, libID string, libType media.LibraryType, offset, limit int) ([]media.ListItem, int, error)
	onSetWatch  func(ctx context.Context, itemID string, played bool) error
	onDeletePl  func(ctx context.Context, id string) error
	onSummary   func(ctx context.Context, id string) (string, error)
}

func (b *stubBackend) Libraries(context.Context) ([]media.Library, error) {
	b.libCalls.Add(1)
	return b.libraries, nil
}

func (b *stubBackend) LibraryItems(ctx context.Context, libID string, libType media.LibraryType, offset, limit int) ([]media.ListItem, int, error) {
	b.itemCalls.Add(1)
	if b.onItems != nil {
		return b.onItems(ctx, libID, libType, offset, limit)
	}
	if offset > 0 {
		return nil, len(b.items[libID]), nil
	}
	list := b.items[libID]
	return list, len(list), nil
}

func (b *stubBackend) Seasons(_ context.Context, showID string) ([]*media.Season, error) {
	return b.seasons[showID], nil
}

func (b *stubBackend) Episodes(_ context.Context, seasonID string) ([]*media.Item, error) {
	return b.episodes[seasonID], nil
}

func (b *stubBackend) SetWatched(ctx context.Context, itemID string, played bool) error {
	b.watchCalls.Add(1)
	if b.onSetWatch != nil {
		return b.onSetWatch(ctx, itemID, played)
	}
	return nil
}

func (b *stubBackend) SupportsShowPlaylists() bool { return b.showPlaylists }

func (b *stubBackend) Playlists(context.Context) ([]*media.Playlist, error) {
	return b.playlists, nil
}

func (b *stubBackend) PlaylistItems(_ context.Context, id string) ([]media.ListItem, error) {
	return b.playlistItems[id], nil
}

func (b *stubBackend) CreatePlaylist(_ context.Context, title, _ string) error {
	b.playlists = append(b.playlists, &media.Playlist{ID: "new-" + title, Title: title})
	return nil
}

func (b *stubBackend) AddToPlaylist(_ context.Context, plID, itemID string) error {
	b.added = append(b.added, plID+":"+itemID)
	return nil
}

func (b *stubBackend) RemoveFromPlaylist(_ context.Context, plID, itemID string) error {
	b.removed = append(b.removed, plID+":"+itemID)
	return nil
}

func (b *stubBackend) DeletePlaylist(ctx context.Context, id string) error {
	if b.onDeletePl != nil {
		return b.onDeletePl(ctx, id)
	}
	var kept []*media.Playlist
	for _, p := range b.playlists {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	b.playlists = kept
	return nil
}

func (b *stubBackend) Summary(ctx context.Context, id string) (string, error) {
	if b.onSummary != nil {
		return b.onSummary(ctx, id)
	}
	return b.summaries[id], nil
}

type stubPlayback struct {
	calls []struct {
		item media.Item
		at   time.Duration
	}
	err error
}

func (p *stubPlayback) Play(_ context.Context, item media.Item, at time.Duration) error {
	p.calls = append(p.calls, struct {
		item media.Item
		at   time.Duration
	}{item: item, at: at})
	return p.err
}

func testModel(t *testing.T) *Model {
	t.Helper()
	b := &stubBackend{
		libraries: []media.Library{
			{ID: "a", Name: "A", Type: media.LibraryMovie},
			{ID: "b", Name: "B", Type: media.LibraryMovie},
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)
	return m
}

func updateModel(m *Model, msg tea.Msg) *Model {
	m.Update(msg)
	return m
}

// runCmd executes non-timer commands synchronously so tests don't block on
// UI timers (200ms spinner delay, 3s/6s notice expiry, 100ms tick).
func runCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(50 * time.Millisecond):
		return
	}
	if msg == nil {
		return
	}
	switch v := msg.(type) {
	case tea.BatchMsg:
		for _, sub := range v {
			runCmd(m, sub)
		}
	case tickMsg, showSpinnerMsg, clearNoticeMsg, summaryDebounceMsg:
		return
	default:
		_, next := m.Update(msg)
		runCmd(m, next)
	}
}

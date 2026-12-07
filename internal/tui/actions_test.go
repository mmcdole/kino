package tui

import (
	"errors"
	"testing"

	"github.com/mmcdole/kino/internal/catalog"
)

func TestUnrelatedActionErrorLeavesColumnLoading(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	req := m.requests.beginAction("playback:x")
	m = updateModel(m, actionMsg{Request: req, Playback: true, Err: errors.New("player unavailable")})
	if !m.topColumn().isLoading() {
		t.Fatal("player error stopped column loading")
	}
}

func TestPlaylistRemovalsForDifferentItemsAreIndependent(t *testing.T) {
	m := testModel(t)
	first := m.beginRemoveFromPlaylist("p", "a")
	second := m.beginRemoveFromPlaylist("p", "b")
	if first == nil || second == nil {
		t.Fatal("a pending removal blocked a different item")
	}
	if m.requests.active["write:playlist:p:a"].ID == 0 {
		t.Fatal("first removal is not pending")
	}
	m.beginRemoveFromPlaylist("p", "a")
	if m.notice.Text == "" {
		t.Fatal("duplicate removal was ignored silently")
	}
}

func TestPlaylistAddAndRemoveOfOneItemCannotReorder(t *testing.T) {
	m := testModel(t)
	m.beginAddToPlaylist("p", "a")
	m.beginRemoveFromPlaylist("p", "a")
	if m.notice.Text == "" {
		t.Fatal("a removal started while the add of the same item was pending")
	}
}

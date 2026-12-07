package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/search"
)

func TestFailureFromAbandonedViewCannotFailCurrentLoad(t *testing.T) {
	m := testModel(t)
	a, b := catalog.Library(m.libraries[0]), catalog.Library(m.libraries[1])
	m.pushColumn(a, "A")
	old := m.requests.active[viewOwner(a)]
	m.handleBack()
	m.pushColumn(b, "B")
	m = updateModel(m, loadDoneMsg{Request: old, Err: errors.New("A failed")})
	if !m.topColumn().IsLoading() {
		t.Fatal("abandoned request failed the current view")
	}
	if m.notice.Text != "" {
		t.Fatal("abandoned error displayed")
	}
}

func TestBackgroundCompletionUpdatesOpenCachedView(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	view := m.requests.active[viewOwner(r)]
	cached := state(r, 0, "old")
	cached.Validated, cached.Fetching, cached.Attempt = false, true, 1
	m = publish(m, cached)
	col := m.topColumn()
	if col.IsLoading() || !col.IsRefreshing() || col.ItemCount() != 1 {
		t.Fatal("cached refresh hid content or lost its indicator")
	}
	m.loadCollection(r, catalog.Revalidate, true)
	background := m.requests.active[syncOwner(r)]
	m = publish(m, state(r, 1, "new", "old"))
	m = updateModel(m, loadDoneMsg{Request: background})
	if col.ItemCount() != 2 || col.SelectedMediaItem().ID != "old" {
		t.Fatal("sync did not update and preserve selection")
	}
	if !col.IsRefreshing() {
		t.Fatal("one completion cleared another pending request")
	}
	m = updateModel(m, loadDoneMsg{Request: view})
	if col.IsRefreshing() {
		t.Fatal("completed refresh left spinner running")
	}
}

func TestRefreshFailureRetainsContentAndStopsSpinner(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	req := m.requests.active[viewOwner(r)]
	failed := state(r, 1, "old")
	failed.Err = media.ErrServerOffline
	m = publish(m, failed)
	m = updateModel(m, loadDoneMsg{Request: req, Err: media.ErrServerOffline})
	col := m.topColumn()
	if col.IsLoading() || col.IsRefreshing() || col.ItemCount() != 1 || !col.HasLoadFailed() {
		t.Fatal("failed refresh discarded usable view, left spinner, or hid retry")
	}
	if m.notice.Kind != noticeError {
		t.Fatal("failed refresh was silent")
	}
}

func TestColdStartupFailureKeepsRetryableRoot(t *testing.T) {
	m := NewModel(context.Background(), nil, nil, nil, search.NewIndex(), Options{})
	t.Cleanup(m.requests.cancel)
	m.loadCollection(catalog.Libraries(), catalog.Revalidate, false)
	r := catalog.Libraries()
	req := m.requests.active[viewOwner(r)]
	m = updateModel(m, loadDoneMsg{Request: req, Err: media.ErrServerOffline})
	if m.topColumn() == nil || m.topColumn().IsLoading() {
		t.Fatal("failed startup has no retryable root")
	}
	cmd := m.handleRefresh()
	if cmd == nil {
		t.Fatal("r cannot retry cold startup")
	}
}

// fetching is a state whose server attempt is in flight.
func fetching(st catalog.State, attempt uint64) catalog.State {
	st.Fetching, st.Attempt = true, attempt
	return st
}

// showSpinner publishes st and lets its indicator delay elapse.
func showSpinner(m *Model, st catalog.State) *Model {
	m = publish(m, st)
	return updateModel(m, showLoadingMsg{Key: st.Collection.Key(), Attempt: st.Attempt})
}

func TestCachedNavigationIsQuietAndHonorsCountPreference(t *testing.T) {
	for _, showCounts := range []bool{false, true} {
		m := testModel(t)
		m.libraryColumn().SetSize(40, 20)
		m.libraryColumn().SetShowLibraryCounts(showCounts)
		r := catalog.Library(m.libraries[0])
		m.pushColumn(r, "A")
		req := m.requests.active[viewOwner(r)]
		cached := state(r, 1, "one", "two")
		cached.Validated = false
		m = publish(m, cached)
		m = updateModel(m, loadDoneMsg{Request: req})
		row := m.libraryColumn().View(true)
		if strings.Contains(row, "✓") || strings.Contains(row, spinnerFrames[0]) || m.activeSyncCount() != 0 {
			t.Fatal("cache hit announced synchronization")
		}
		if strings.Contains(row, "A (2)") != showCounts {
			t.Fatal("count preference ignored")
		}
		if m.notice.Text != "" {
			t.Fatal("routine read produced a notice")
		}
	}
}

func TestNetworkIndicatorIsDelayedAndLateTimerCannotReviveIt(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	m = publish(m, fetching(catalog.State{Collection: r}, 1))
	if m.activeSyncCount() != 0 {
		t.Fatal("spinner shown before delay")
	}
	m = updateModel(m, showLoadingMsg{Key: r.Key(), Attempt: 1})
	if m.activeSyncCount() != 1 {
		t.Fatal("slow server request has no indicator")
	}
	m = publish(m, state(r, 1, "one"))
	m = updateModel(m, showLoadingMsg{Key: r.Key(), Attempt: 1})
	if m.activeSyncCount() != 0 {
		t.Fatal("late timer revived completed activity")
	}

	m = publish(m, fetching(state(r, 1, "one"), 2))
	m = updateModel(m, showLoadingMsg{Key: r.Key(), Attempt: 1})
	if m.activeSyncCount() != 0 {
		t.Fatal("an earlier attempt's timer activated a newer attempt")
	}
}

func TestProgressDoesNotReplaceCompleteCount(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	st := fetching(state(r, 4, "one", "two"), 1)
	m = showSpinner(m, st)
	st.Progress = catalog.Progress{Loaded: 1, Total: 10}
	m = publish(m, st)
	lib := m.libraryStates[r.LibraryID]
	if !lib.Summary.Known || lib.Summary.Count != 2 || lib.Activity.Loaded != 1 || lib.Activity.Total != 10 {
		t.Fatalf("progress and collection summary conflated: %+v", lib)
	}
	st.Fetching, st.Err = false, media.ErrServerOffline
	m = publish(m, st)
	if m.libraryStates[r.LibraryID].Summary.Count != 2 {
		t.Fatal("failure discarded known count")
	}
}

func TestErrorShowsRetryUntilValidatedResult(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	m = updateModel(m, loadDoneMsg{Request: m.requests.active[viewOwner(r)], Err: media.ErrItemNotFound})
	failed := state(r, 4, "one", "two")
	failed.Err = media.ErrItemNotFound
	m = publish(m, failed)
	if lib := m.libraryStates[r.LibraryID]; lib.Summary.Count != 2 || lib.Error == nil || !m.topColumn().HasLoadFailed() {
		t.Fatal("failure replaced cached summary or lost its retry state")
	}
	m = publish(m, state(r, 5, "one", "two"))
	if m.libraryStates[r.LibraryID].Error != nil || m.topColumn().HasLoadFailed() {
		t.Fatal("validated result did not clear error")
	}
}

func TestNetworkIndicatorTracksAllSubscribersAndNavigation(t *testing.T) {
	m := testModel(t)
	r := catalog.Library(m.libraries[0])
	m.pushColumn(r, "A")
	m.loadCollection(r, catalog.Revalidate, true)
	sync := m.requests.active[syncOwner(r)]
	m = showSpinner(m, fetching(catalog.State{Collection: r}, 1))
	m = updateModel(m, loadDoneMsg{Request: sync})
	if m.activeSyncCount() != 1 {
		t.Fatal("one subscriber stopped another's indicator")
	}
	m.handleBack()
	if m.activeSyncCount() != 0 {
		t.Fatal("abandoned view left library spinning")
	}
}

func TestSpinnerTicksOnlyWhileSomethingAnimates(t *testing.T) {
	m := testModel(t)
	if _, cmd := m.Update(tickMsg{}); cmd != nil || m.ticking {
		t.Fatal("idle model scheduled another tick")
	}
	r := catalog.Seasons("a", "show")
	m.pushColumn(r, "Show")
	m = showSpinner(m, fetching(catalog.State{Collection: r}, 1))
	if !m.ticking {
		t.Fatal("a visible spinner did not start ticking")
	}
	m = publish(m, state(r, 1, "s1"))
	if _, cmd := m.Update(tickMsg{}); cmd != nil || m.ticking {
		t.Fatal("tick continued after the spinner stopped")
	}
}

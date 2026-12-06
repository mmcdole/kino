package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
)

// collectionSummary describes the last accepted complete snapshot.
// Known distinguishes an empty collection from one that has not loaded.
type collectionSummary struct {
	Count int
	Known bool
	Stale bool
}

// loadActivity describes visible network activity, independently of content.
type loadActivity struct {
	Visible bool
	Loaded  int
	Total   int
}

// collectionFeedback is derived from content and all live subscribers.
type collectionFeedback struct {
	Pending  bool
	Summary  collectionSummary
	Activity loadActivity
	Error    error
}

const loadingIndicatorDelay = 200 * time.Millisecond

// showLoadingCmd reveals the activity indicator for one server attempt if it
// is still running after the delay, so quick loads never flash a spinner.
func showLoadingCmd(key string, attempt uint64) tea.Cmd {
	return tea.Tick(loadingIndicatorDelay, func(time.Time) tea.Msg { return showLoadingMsg{Key: key, Attempt: attempt} })
}

// updateCollectionFeedback derives one feedback value from the collection's
// state and this model's subscriptions, and hands it to every place that
// shows the collection.
func (m *Model) updateCollectionFeedback(r catalog.Collection) {
	key := r.Key()
	st := m.collections[key]
	pending := m.pending(r)

	var activity loadActivity
	if m.showsActivity(st) {
		activity = loadActivity{Visible: true, Loaded: st.Progress.Loaded, Total: st.Progress.Total}
	}
	feedback := collectionFeedback{
		Pending: pending, Activity: activity, Error: st.Err,
		Summary: collectionSummary{Count: len(st.Snapshot.Items), Known: st.Known, Stale: st.Snapshot.Stale || st.Err != nil},
	}
	for _, col := range m.columns {
		if col.collection.Key() == key {
			col.SetFeedback(feedback)
		}
	}
	if id := libraryStateID(r); id != "" && (id == playlistsLibraryID || m.findLibrary(id) != nil) {
		m.libraryStates[id] = feedback
		m.updateLibraryStates()
	}
}

// pending reports whether this model is waiting on a load of r.
func (m *Model) pending(r catalog.Collection) bool {
	_, view := m.requests.active[viewOwner(r)]
	_, sync := m.requests.active[syncOwner(r)]
	return view || sync
}

// showsActivity reports whether a collection's spinner is on screen: this
// model is waiting on it, and its server attempt has outlasted the delay.
func (m *Model) showsActivity(st catalog.State) bool {
	return st.Fetching && st.Attempt != 0 && m.indicators[st.Collection.Key()] == st.Attempt && m.pending(st.Collection)
}

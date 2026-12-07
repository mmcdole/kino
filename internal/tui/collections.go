package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// Collections hold the catalog's latest published state. The catalog decides
// ordering and freshness; the model only displays the newest state it has.

func (m *Model) collection(col catalog.Collection) catalog.State {
	return m.collections[col.Key()]
}

// librariesKnown reports whether the model has a library list to check
// library-scoped collections against.
func (m *Model) librariesKnown() bool {
	return m.collection(catalog.Libraries()).Known
}

func (m *Model) loadCollection(col catalog.Collection, policy catalog.Policy, background bool) tea.Cmd {
	owner := viewOwner(col)
	if background {
		owner = syncOwner(col)
	}
	if old, ok := m.requests.active[owner]; ok && policy != catalog.Refresh && old.collection.Version == col.Version {
		return nil
	}
	req := m.requests.beginLoad(owner, col)
	m.updateCollectionFeedback(col)
	return loadCmd(m.catalog, req, policy)
}

// handleLoadDone reports the outcome of this model's own request. Content
// and loading state come from the catalog's published state instead.
func (m *Model) handleLoadDone(msg loadDoneMsg) tea.Cmd {
	if !m.requests.owns(msg.Request) {
		return nil
	}
	m.requests.finish(msg.Request)
	col := msg.Request.collection
	var cmds []tea.Cmd
	if msg.Err != nil {
		if p := m.pendingSelect; p != nil && p.key == col.Key() {
			m.pendingSelect = nil
		}
		cmds = append(cmds, m.notifyError("Loading "+m.collectionName(col), msg.Err))
	} else {
		// The load has settled, including from a fresh cache that publishes
		// no new state, so a pending selection is decided now.
		cmds = append(cmds, m.trySelect(col.Key(), true))
	}
	if msg.Warning != nil {
		cmds = append(cmds, m.notifyError("Loaded "+m.collectionName(col), msg.Warning))
	}
	m.updateCollectionFeedback(col)
	return tea.Batch(cmds...)
}

// applyState records a published state and projects content that changed.
func (m *Model) applyState(st catalog.State) tea.Cmd {
	col := st.Collection
	key := col.Key()
	if col.LibraryID != "" && m.librariesKnown() && m.findLibrary(col.LibraryID) == nil {
		return nil // the library was removed; late states cannot recreate it
	}
	prev := m.collections[key]
	m.collections[key] = st

	var cmds []tea.Cmd
	if st.Fetching && st.Attempt != prev.Attempt {
		cmds = append(cmds, showLoadingCmd(key, st.Attempt))
	}
	changed := st.Known && (!prev.Known || st.Revision != prev.Revision)
	if changed {
		m.project(col, st)
	}
	if col.Kind == catalog.KindLibraries && changed && (!prev.Known || st.Validated) {
		if st.Validated {
			m.pruneLibraryRequests()
		}
		cmds = append(cmds, m.syncLibraries(catalog.Revalidate))
	}
	if changed && st.Validated {
		m.pruneNavigation()
	}
	if st.Known {
		cmds = append(cmds, m.trySelect(key, false))
	}
	m.updateCollectionFeedback(col)
	return tea.Batch(cmds...)
}

// project shows state items in every column displaying its collection and
// feeds library contents to the search index.
func (m *Model) project(col catalog.Collection, st catalog.State) {
	if col.Kind == catalog.KindLibraries {
		m.libraries = nil
		for _, item := range st.Items {
			if lib, ok := item.(*media.Library); ok {
				m.libraries = append(m.libraries, *lib)
			}
		}
		m.libraryColumn().replaceItems(media.LibraryItems(m.allLibraryEntries()))
	} else {
		for _, c := range m.columns {
			if c.collection.Key() == col.Key() {
				c.replaceItems(st.Items)
			}
		}
	}
	if col.Kind == catalog.KindMovies || col.Kind == catalog.KindShows || col.Kind == catalog.KindMixed {
		m.searchIndex.ReplaceLibrary(col.LibraryID, st.Revision, st.Items)
		if m.overlay == overlaySearch {
			m.refreshSearch()
		}
	}
}

// syncLibraries loads every library, and the playlists when the server has
// them, in the background.
func (m *Model) syncLibraries(policy catalog.Policy) tea.Cmd {
	var cmds []tea.Cmd
	for _, lib := range m.libraries {
		cmds = append(cmds, m.loadCollection(catalog.Library(lib), policy, true))
	}
	if m.opts.HasPlaylists {
		cmds = append(cmds, m.loadCollection(catalog.Playlists(), policy, true))
	}
	return tea.Batch(cmds...)
}

func (m *Model) topCollection() (catalog.Collection, bool) {
	if col := m.topColumn(); col != nil {
		return col.collection, true
	}
	return catalog.Collection{}, false
}

func (m *Model) collectionName(col catalog.Collection) string {
	if col.Kind == catalog.KindLibraries {
		return "libraries"
	}
	if col.Kind == catalog.KindPlaylists {
		return "playlists"
	}
	for _, c := range m.columns {
		if c.collection.Key() == col.Key() {
			return c.title
		}
	}
	if lib := m.findLibrary(col.LibraryID); lib != nil {
		return lib.Name
	}
	return "items"
}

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
func (m *Model) updateCollectionFeedback(col catalog.Collection) {
	key := col.Key()
	st := m.collections[key]
	pending := m.pending(col)

	var activity loadActivity
	if m.showsActivity(st) {
		activity = loadActivity{Visible: true, Loaded: st.Progress.Loaded, Total: st.Progress.Total}
	}
	feedback := collectionFeedback{
		Pending: pending, Activity: activity, Error: st.Err,
		Summary: collectionSummary{Count: len(st.Items), Known: st.Known, Stale: st.Stale || st.Err != nil},
	}
	for _, c := range m.columns {
		if c.collection.Key() == key {
			c.feedback = feedback
		}
	}
	if id := libraryStateID(col); id != "" && (id == playlistsLibraryID || m.findLibrary(id) != nil) {
		m.libraryStates[id] = feedback
	}
}

// pending reports whether this model is waiting on a load of col.
func (m *Model) pending(col catalog.Collection) bool {
	_, view := m.requests.active[viewOwner(col)]
	_, sync := m.requests.active[syncOwner(col)]
	return view || sync
}

// showsActivity reports whether a collection's spinner is on screen: this
// model is waiting on it, and its server attempt has outlasted the delay.
func (m *Model) showsActivity(st catalog.State) bool {
	return st.Fetching && st.Attempt != 0 && m.indicators[st.Collection.Key()] == st.Attempt && m.pending(st.Collection)
}

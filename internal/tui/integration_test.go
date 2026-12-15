package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

func TestStartupBrowsingWatchRollupAndPlaylistDelete(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{
			{ID: "shows", Name: "TV Shows", Type: media.LibraryShow},
		},
		items: map[string][]media.ListItem{
			"shows": {
				&media.Show{ID: "show1", Title: "Andor", LibraryID: "shows", EpisodeCount: 12, UnwatchedCount: 5},
			},
		},
		seasons: map[string][]*media.Season{
			"show1": {{ID: "s1", ShowID: "show1", ShowTitle: "Andor", SeasonNum: 1, Title: "Season 1", EpisodeCount: 12, UnwatchedCount: 5}},
		},
		episodes: map[string][]*media.Item{
			"s1": {{
				ID: "ep1", Title: "Kassa", Type: media.TypeEpisode,
				ShowID: "show1", ParentID: "s1", ViewOffset: 2 * time.Minute,
			}},
		},
		playlists: []*media.Playlist{{ID: "pl1", Title: "Watch Later", ItemCount: 1}},
		playlistItems: map[string][]media.ListItem{
			"pl1": {&media.Item{ID: "ep1", Title: "Kassa", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1"}},
		},
	}

	cat := catalog.New(b, t.TempDir())
	play := &stubPlayback{}
	m := New(context.Background(), cat, play, Options{ShowWatchStatus: true, ShowLibraryCounts: true})
	t.Cleanup(m.cancel)
	m = updateModel(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// Init loads libraries and syncs them in the background.
	runCmd(m, m.Init())
	if len(m.libraries) != 1 || m.libraryStatus["shows"].count != 1 {
		t.Fatalf("startup sync failed: libs=%v status=%+v", m.libraries, m.libraryStatus["shows"])
	}

	// Drill into TV Shows -> Andor -> Season 1 -> Kassa.
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter})) // TV Shows
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter})) // Andor -> Seasons
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter})) // Season 1 -> Episodes
	if len(m.columns) != 4 || m.topColumn().kind != colEpisodes {
		t.Fatalf("expected 4 columns at episodes, got len=%d top=%v", len(m.columns), m.topColumn().kind)
	}

	// Enter resumes from ViewOffset; p plays from start.
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter}))
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("p")}))
	if len(play.calls) != 2 || play.calls[0].at != 2*time.Minute || play.calls[1].at != 0 {
		t.Fatalf("unexpected playback offsets: %+v", play.calls)
	}

	// Mark watched: patches episode AND parent season + show unwatched counts in open columns.
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("w")}))
	ep := m.columns[3].selectedMediaItem()
	season := m.columns[2].selectedItem().(*media.Season)
	show := m.columns[1].selectedItem().(*media.Show)
	if !ep.IsPlayed || ep.ViewOffset != 0 {
		t.Fatalf("episode column not refreshed: %+v", ep)
	}
	if season.UnwatchedCount != 4 || show.UnwatchedCount != 4 {
		t.Fatalf("parent unwatched counts not rolled up: season=%d show=%d", season.UnwatchedCount, show.UnwatchedCount)
	}

	// Navigate back to root, open Playlists, delete pl1 via confirmation.
	m.popTo(1)
	m.libraryColumn().selectByID(playlistsLibraryID)
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter})) // Playlists
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")}))
	if m.overlay != overlayConfirmDelete {
		t.Fatalf("expected delete confirmation overlay, got %v", m.overlay)
	}
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}))
	if len(b.playlists) != 0 || m.libraryStatus[playlistsLibraryID].count != 0 {
		t.Fatalf("playlist delete did not refresh playlists: backend=%d status=%+v", len(b.playlists), m.libraryStatus[playlistsLibraryID])
	}
}

func TestOpeningLibraryReusesInFlightSyncWithoutDuplicateFetch(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	b := &stubBackend{
		libraries: []media.Library{{ID: "movies", Name: "Movies", Type: media.LibraryMovie}},
		onItems: func(context.Context, media.Library, int, int) ([]media.ListItem, int, error) {
			close(started)
			<-release
			return []media.ListItem{&media.Item{ID: "m1", Title: "Dune"}}, 1, nil
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)

	// Start background sync (without waiting yet).
	syncCmd := m.loadLibrary(b.libraries[0], normalLoad)
	done := make(chan tea.Msg, 1)
	go func() {
		// Extract the fetch command from the batch.
		if batch, ok := syncCmd().(tea.BatchMsg); ok {
			done <- batch[0]()
		}
	}()
	<-started

	// User opens Movies while sync is still running: must not start a second fetch.
	if openCmd := m.openLibrary(b.libraries[0]); openCmd != nil {
		t.Fatal("openLibrary fired a duplicate fetch while background sync was active")
	}
	if !m.topColumn().load.loading {
		t.Fatal("open library column should share active background sync loadState")
	}

	close(release)
	m = updateModel(m, <-done)
	if b.itemCalls.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", b.itemCalls.Load())
	}
	if m.topColumn().load.loading || m.topColumn().selectedMediaItem().ID != "m1" {
		t.Fatalf("open column did not receive synced items: loading=%v item=%+v", m.topColumn().load.loading, m.topColumn().selectedMediaItem())
	}
}

func TestRemovedShowPrunesOrphanedColumns(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{{ID: "shows", Name: "Shows", Type: media.LibraryShow}},
		items: map[string][]media.ListItem{
			"shows": {&media.Show{ID: "show1", Title: "Andor"}},
		},
		seasons: map[string][]*media.Season{
			"show1": {{ID: "s1", ShowID: "show1", SeasonNum: 1}},
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)

	runCmd(m, m.openLibrary(b.libraries[0]))
	runCmd(m, m.openSelected()) // into Andor seasons
	if len(m.columns) != 3 {
		t.Fatalf("expected 3 columns, got %d", len(m.columns))
	}

	// Server removes show1; refreshing the shows library prunes the seasons column.
	b.items["shows"] = nil
	runCmd(m, m.loadLibrary(b.libraries[0], forcedLoad))
	if len(m.columns) != 2 || m.footer.notice.Kind != noticeAlert {
		t.Fatalf("orphaned column was not pruned: cols=%d notice=%+v", len(m.columns), m.footer.notice)
	}
}

func TestSetWatchedFailureShowsErrorAndReloads(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{{ID: "movies", Name: "Movies", Type: media.LibraryMovie}},
		items: map[string][]media.ListItem{
			"movies": {&media.Item{ID: "m1", Title: "Dune", LibraryID: "movies"}},
		},
		onSetWatch: func(context.Context, string, bool) error { return errors.New("server offline") },
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(b.libraries)

	runCmd(m, m.openLibrary(b.libraries[0]))
	beforeCalls := b.itemCalls.Load()
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("w")}))

	if m.footer.notice.Kind != noticeError {
		t.Fatalf("expected error notice, got %+v", m.footer.notice)
	}
	if b.itemCalls.Load() <= beforeCalls {
		t.Fatal("failed SetWatched did not reload active column")
	}
}

func TestFilteredParentIsNotFalselyPrunedAndRefreshAllFetchesOnce(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{
			{ID: "movies", Name: "Movies", Type: media.LibraryMovie, UpdatedAt: 1},
			{ID: "shows", Name: "TV Shows", Type: media.LibraryShow, UpdatedAt: 1},
		},
		items: map[string][]media.ListItem{
			"movies": {&media.Item{ID: "m1", Title: "Dune", Type: media.TypeMovie}},
			"shows":  {&media.Show{ID: "s1", Title: "Andor"}},
		},
	}
	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	runCmd(m, m.Init())

	// Filter root column so "Movies" is hidden, then open Movies via library push.
	m.libraryColumn().setFilter("TV")
	runCmd(m, m.openLibrary(b.libraries[0]))
	if len(m.columns) != 2 || m.topColumn().id != "movies" {
		t.Fatalf("filtered parent falsely pruned open Movies column: len=%d", len(m.columns))
	}

	// Press R (refresh all) with bumped UpdatedAt: each library should be fetched once, not twice.
	b.libraries[0].UpdatedAt = 2
	b.libraries[1].UpdatedAt = 2
	before := b.itemCalls.Load()
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")}))
	if got := b.itemCalls.Load() - before; got != 2 {
		t.Fatalf("refresh-all fetched %d library calls for 2 libraries, want 2", got)
	}
	// A non-forced load must use the refreshed library version and hit the cache.
	runCmd(m, m.loadColumn(m.topColumn(), normalLoad))
	if got := b.itemCalls.Load() - before; got != 2 {
		t.Fatalf("reloading the open library bypassed the fresh cache: %d calls", got)
	}
}

func TestMixedSmartAndBuiltInLists(t *testing.T) {
	b := &stubBackend{
		libraries: []media.Library{
			{ID: "shows", Name: "TV Shows", Type: media.LibraryShow},
		},
		items: map[string][]media.ListItem{
			"shows": {&media.Show{ID: "show1", Title: "Andor", LibraryID: "shows"}},
		},
		seasons: map[string][]*media.Season{
			"show1": {{ID: "s1", ShowID: "show1", ShowTitle: "Andor", SeasonNum: 1, Title: "Season 1"}},
		},
		playlists: []*media.Playlist{
			{ID: "wl", Title: "Watchlist", BuiltIn: true, ItemCount: 2},
			{ID: "smart1", Title: "Unwatched", Smart: true, ItemCount: 1},
		},
		showPlaylists: true,
		playlistItems: map[string][]media.ListItem{
			"wl": {
				&media.Show{ID: "show1", Title: "Andor"},
				&media.Item{ID: "m1", Title: "Dune", Type: media.TypeMovie},
			},
			"smart1": {
				&media.Item{ID: "m1", Title: "Dune", Type: media.TypeMovie},
			},
		},
	}

	cat := catalog.New(b, "")
	m := New(context.Background(), cat, &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m = updateModel(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	runCmd(m, m.Init())

	// Open Playlists: pressing x on built-in Watchlist is blocked with info notice.
	m.libraryColumn().selectByID(playlistsLibraryID)
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter}))
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")}))
	if m.overlay != overlayNone || m.footer.notice.Kind != noticeInfo {
		t.Fatalf("built-in Watchlist should not open delete confirmation: overlay=%v notice=%+v", m.overlay, m.footer.notice)
	}

	// Open Watchlist: first item is a Show, Enter drills into its seasons.
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter}))
	if m.topColumn().kind != colPlaylistItems {
		t.Fatalf("expected colPlaylistItems, got %v", m.topColumn().kind)
	}
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter}))
	if m.topColumn().kind != colSeasons || m.topColumn().id != "show1" {
		t.Fatalf("expected to drill into show from list, got kind=%v id=%q", m.topColumn().kind, m.topColumn().id)
	}

	// Go back to Watchlist and press Space on the show: smart list is excluded, Watchlist is checked.
	m.handleBack()
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")}))
	rows := m.playlistModal.rows
	if m.overlay != overlayPlaylists || len(rows) != 1 || rows[0].playlist.ID != "wl" || !rows[0].checked {
		t.Fatalf("unexpected playlist modal for show: overlay=%v rows=%+v", m.overlay, rows)
	}
	toggle := tea.KeyMsg{Type: tea.KeySpace}
	m.handleKeyMsg(toggle)
	if changes := m.playlistModal.changes(); len(changes) != 1 || changes[0].PlaylistID != "wl" || changes[0].Add {
		t.Fatalf("expected Watchlist removal, got %+v", changes)
	}
	m.handleKeyMsg(toggle)
	if changes := m.playlistModal.changes(); len(changes) != 0 {
		t.Fatalf("toggling twice should undo the change, got %+v", changes)
	}
	// Close modal without changes, then press x on the show in Watchlist to remove it.
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEsc}))
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")}))
	if len(b.removed) != 1 || b.removed[0] != "wl:show1" {
		t.Fatalf("expected show removal from Watchlist, got %v", b.removed)
	}

	// Go back to Playlists, open Smart list, press x: blocked with info notice, no backend call.
	m.handleBack()
	m.topColumn().selectByID("smart1")
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter}))
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")}))
	if len(b.removed) != 1 || m.footer.notice.Kind != noticeInfo {
		t.Fatalf("smart list item removal should be blocked: removed=%v notice=%+v", b.removed, m.footer.notice)
	}

	// On Plex and Jellyfin, Space on a show is rejected.
	plexStub := &stubBackend{
		libraries: []media.Library{{ID: "shows", Name: "TV Shows", Type: media.LibraryShow}},
		items: map[string][]media.ListItem{
			"shows": {&media.Show{ID: "show1", Title: "Andor", LibraryID: "shows"}},
		},
		playlists: []*media.Playlist{{ID: "p1", Title: "Queue"}},
	}
	pm := New(context.Background(), catalog.New(plexStub, ""), &stubPlayback{}, Options{})
	t.Cleanup(pm.cancel)
	pm = updateModel(pm, tea.WindowSizeMsg{Width: 120, Height: 40})
	runCmd(pm, pm.Init())
	runCmd(pm, pm.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter})) // TV Shows
	runCmd(pm, pm.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")}))
	if pm.overlay != overlayNone || pm.footer.notice.Kind != noticeInfo {
		t.Fatalf("Space on show should be refused on non-show-playlist backends: overlay=%v notice=%+v", pm.overlay, pm.footer.notice)
	}
}

func TestOpenPlaylistUsesRefreshedRulesEvenWhenFilteredOut(t *testing.T) {
	b := &stubBackend{
		playlists: []*media.Playlist{{ID: "p", Title: "Queue"}, {ID: "other", Title: "Other"}},
		playlistItems: map[string][]media.ListItem{
			"p": {&media.Item{ID: "movie", Title: "Dune"}},
		},
	}
	m := New(context.Background(), catalog.New(b, ""), &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	m.setLibraries(nil)
	runCmd(m, m.openSelected())
	parent := m.topColumn()
	runCmd(m, m.openSelected())
	parent.setFilter("Other")

	b.playlists[0] = &media.Playlist{ID: "p", Title: "Recommended", Smart: true}
	runCmd(m, m.loadPlaylists(forcedLoad))
	if col := m.topColumn(); col.kind != colPlaylistItems || col.title != "Recommended" || col.selectedMediaItem() == nil {
		t.Fatalf("expected renamed playlist with its movie, got %q (%v)", col.title, col.kind)
	}
	runCmd(m, m.handleDelete())
	if len(b.removed) != 0 || m.footer.notice.Kind != noticeInfo {
		t.Fatalf("newly smart list allowed removal: removed=%v notice=%+v", b.removed, m.footer.notice)
	}
}

func TestBackKeepsSharedLoadAndCancelsChild(t *testing.T) {
	m := testModel(t)
	m.openLibrary(m.libraries[0])
	lib := m.topColumn()
	shared, _ := m.beginLoad(lib.load, normalLoad)
	m.openSeasons(lib.id, &media.Show{ID: "show"})
	child, _ := m.beginLoad(m.topColumn().load, normalLoad)
	m.popTo(1)
	if child.Err() != context.Canceled || shared.Err() != nil {
		t.Fatalf("unexpected cancellation: child=%v shared=%v", child.Err(), shared.Err())
	}
}

func TestSupersededLoadIgnoresLateSpinnerAndResult(t *testing.T) {
	m := testModel(t)
	m.openLibrary(m.libraries[0])
	col := m.topColumn()
	previous, old := m.beginLoad(col.load, normalLoad)
	m.revealSpinner(old)
	m.loadColumn(col, forcedLoad)
	if previous.Err() != context.Canceled {
		t.Fatal("refresh did not cancel previous load")
	}
	m.revealSpinner(old)
	m.handleLibraryLoaded(libraryLoadedMsg{libID: col.id, loadID: old, err: errors.New("late failure")})
	if !col.load.loading || col.load.showSpinner || col.load.err != nil {
		t.Fatalf("superseded load changed current state: %+v", col.load)
	}
}

func TestManualRefreshFeedback(t *testing.T) {
	b := &stubBackend{libraries: []media.Library{{ID: "tv", Name: "TV", Type: media.LibraryShow}, {ID: "films", Name: "Films", Type: media.LibraryMovie}}}
	m := New(context.Background(), catalog.New(b, ""), &stubPlayback{}, Options{})
	t.Cleanup(m.cancel)
	runCmd(m, m.Init())
	tv := m.statusFor("tv")
	if tv.refreshed() {
		t.Fatal("startup showed manual feedback")
	}
	m.libraryColumn().moveTo(0)
	m.handleRefresh()
	st := m.statusFor(m.libraryColumn().selectedLibrary().ID)
	old := clearRefreshMsg{&st.loadState, st.loadID}
	if cmd := st.finishSync(0, nil); cmd == nil || !st.refreshed() {
		t.Fatal("fast refresh had no feedback")
	}
	runCmd(m, m.handleRefreshAll())
	m.update(old)
	for _, id := range []string{"tv", "films", playlistsLibraryID} {
		s := m.statusFor(id)
		if !s.refreshed() {
			t.Fatalf("missing feedback for %s", id)
		}
		m.update(clearRefreshMsg{&s.loadState, s.loadID})
		if s.refreshed() {
			t.Fatal("feedback did not expire")
		}
	}
	m.handleRefresh()
	st.finishSync(0, errors.New("offline"))
	if st.refreshed() {
		t.Fatal("failed refresh marked successful")
	}
}

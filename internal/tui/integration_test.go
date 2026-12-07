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
		playlistItems: map[string][]*media.Item{
			"pl1": {{ID: "ep1", Title: "Kassa", Type: media.TypeEpisode, ShowID: "show1", ParentID: "s1"}},
		},
	}

	cat := catalog.New(b, t.TempDir())
	play := &stubPlayback{}
	m := New(context.Background(), cat, play, Options{HasPlaylists: true, ShowWatchStatus: true, ShowLibraryCounts: true})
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
		onItems: func(context.Context, string, media.LibraryType, int, int) ([]media.ListItem, int, error) {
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
	syncCmd := m.loadLibrary(b.libraries[0], false, true)
	done := make(chan tea.Msg, 1)
	go func() {
		// Extract the fetch command from the batch.
		if batch, ok := syncCmd().(tea.BatchMsg); ok {
			done <- batch[0]()
		}
	}()
	<-started

	// User opens Movies while sync is still running: must not start a second fetch.
	if openCmd := m.pushLibrary(b.libraries[0]); openCmd != nil {
		t.Fatal("pushLibrary fired a duplicate fetch while background sync was active")
	}
	if !m.topColumn().loading {
		t.Fatal("open library column should reflect active background sync")
	}

	close(release)
	m = updateModel(m, <-done)
	if b.itemCalls.Load() != 1 {
		t.Fatalf("expected 1 fetch, got %d", b.itemCalls.Load())
	}
	if m.topColumn().loading || m.topColumn().selectedMediaItem().ID != "m1" {
		t.Fatalf("open column did not receive synced items: loading=%v item=%+v", m.topColumn().loading, m.topColumn().selectedMediaItem())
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

	runCmd(m, m.pushLibrary(b.libraries[0]))
	runCmd(m, m.drillSelected()) // into Andor seasons
	if len(m.columns) != 3 {
		t.Fatalf("expected 3 columns, got %d", len(m.columns))
	}

	// Server removes show1; refreshing the shows library prunes the seasons column.
	b.items["shows"] = nil
	runCmd(m, m.loadLibrary(b.libraries[0], true, false))
	if len(m.columns) != 2 || m.notice.Kind != noticeAlert {
		t.Fatalf("orphaned column was not pruned: cols=%d notice=%+v", len(m.columns), m.notice)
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

	runCmd(m, m.pushLibrary(b.libraries[0]))
	beforeCalls := b.itemCalls.Load()
	runCmd(m, m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("w")}))

	if m.notice.Kind != noticeError {
		t.Fatalf("expected error notice, got %+v", m.notice)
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
	runCmd(m, m.pushLibrary(b.libraries[0]))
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
	if m.topColumn().library.UpdatedAt != 2 {
		t.Fatalf("open library column kept stale UpdatedAt=%d", m.topColumn().library.UpdatedAt)
	}
}

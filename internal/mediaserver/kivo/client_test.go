package kivo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

const (
	movieLib = "01a12224-94d8-7144-81b1-87d8b41f390d"
	showLib  = "01a12269-7594-712d-ab86-3dfe2b2f068b"
	seriesID = "01a1227b-2659-73c4-bfe5-6a8ae96b477e"
	seasonID = "01a1227b-265a-7176-b148-5e600aa5ff7f"
	episode  = "01a1227b-265a-7177-b4fe-40aa18f5d0df"
	playFile = "01a14d87-75e8-70b0-9d7b-07bcce2ea634"
)

func testClient(t *testing.T, routes map[string]route) (*Client, *fakeKivo, string) {
	t.Helper()
	fake, srv := newFakeKivo(t, routes)
	c := NewClient(srv.URL, "tok", nil)
	c.api.RetryDelay = 0
	return c, fake, srv.URL
}

func assertWorkQuery(t *testing.T, r recorded, library, kind string, offset, limit int) {
	t.Helper()
	var body struct {
		Query struct {
			Kinds []string `json:"kinds"`
		} `json:"query"`
		LibraryID string `json:"libraryId"`
		Offset    int    `json:"offset"`
		Limit     int    `json:"limit"`
	}
	decoder := json.NewDecoder(bytes.NewReader(r.body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		t.Fatal(err)
	}
	if r.method != "POST" || r.path != "/works/query" || r.query != "" ||
		body.LibraryID != library || strings.Join(body.Query.Kinds, ",") != kind || body.Offset != offset || body.Limit != limit {
		t.Fatalf("work query = %s %s?%s %s", r.method, r.path, r.query, r.body)
	}
}

// Audiobooks libraries have no columns in kino, so they're left out.
func TestLibrariesLeaveOutAudiobooks(t *testing.T) {
	c, _, _ := testClient(t, map[string]route{"GET /libraries": {200, "libraries.json"}})
	libs, err := c.Libraries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range libs {
		names = append(names, l.Name+":"+string(l.Type))
	}
	want := "Movies:movie Movies Kids:movie TV:show TV Kids:show Anime:show"
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("libraries = %s, want %s", got, want)
	}
}

// Kivo sends a browse's total on its first page and omits it on later pages.
func TestBrowseReturnsFirstPageTotalAndZeroOnLaterPages(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{"POST /works/query": {200, "movies_page1.json"}})
	ctx := context.Background()
	movies, total, err := c.LibraryItems(ctx, media.Library{ID: movieLib, Type: media.LibraryMovie}, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1999 || len(movies) != 2 {
		t.Fatalf("first page: %d movies of %d", len(movies), total)
	}
	m := movies[0].(*media.Item)
	if m.Title != "The 'Burbs" || m.Year != 1989 || m.ViewOffset != 2744111*time.Millisecond || m.IsPlayed || m.LibraryID != movieLib || m.Type != media.TypeMovie {
		t.Fatalf("movie mapped as %+v", m)
	}
	assertWorkQuery(t, fake.requests()[0], movieLib, "movie", 0, 2)

	fake.routes["POST /works/query"] = route{200, "movies_page2.json"}
	_, total, err = c.LibraryItems(ctx, media.Library{ID: movieLib, Type: media.LibraryMovie}, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Fatalf("second page total = %d, want 0 when omitted", total)
	}
	assertWorkQuery(t, fake.requests()[1], movieLib, "movie", 2, 2)
}

// A series card has the unplayed count but not the episode count, which
// stays zero (unknown) rather than made up.
func TestShowsCarryUnplayedCountOnly(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{"POST /works/query": {200, "shows_page1.json"}})
	shows, total, err := c.LibraryItems(context.Background(), media.Library{ID: showLib, Type: media.LibraryShow}, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	assertWorkQuery(t, fake.requests()[0], showLib, "series", 0, 2)
	s := shows[0].(*media.Show)
	if total != 515 || s.Title != "The 'Burbs" || s.UnwatchedCount != 8 || s.EpisodeCount != 0 {
		t.Fatalf("show mapped as %+v (total %d)", s, total)
	}
}

func TestSeasonsAndEpisodes(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{"GET /works/" + seriesID + "/children": {200, "seasons.json"}})
	ctx := context.Background()
	seasons, err := c.Seasons(ctx, seriesID)
	if err != nil {
		t.Fatal(err)
	}
	if len(seasons) != 1 || seasons[0].SeasonNum != 1 || seasons[0].EpisodeCount != 8 || seasons[0].ShowID != seriesID {
		t.Fatalf("seasons = %+v", seasons[0])
	}
	if q := fake.requests()[0].query; q != "" {
		t.Fatalf("children query = %s", q)
	}

	fake.routes["GET /works/"+seasonID+"/children"] = route{200, "episodes.json"}
	eps, err := c.Episodes(ctx, seasonID)
	if err != nil {
		t.Fatal(err)
	}
	e := eps[0]
	if e.Type != media.TypeEpisode || e.ShowID != seriesID || e.ParentID != seasonID || e.SeasonNum != 1 || e.EpisodeNum != 1 || e.ViewOffset != 730956*time.Millisecond || e.Summary == "" {
		t.Fatalf("episode mapped as %+v", e)
	}
}

func TestSetWatchedPatchesUserState(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{"PATCH /works/" + episode + "/user-state": {200, "user_state.json"}})
	if err := c.SetWatched(context.Background(), episode, true); err != nil {
		t.Fatal(err)
	}
	fake.routes["PATCH /works/"+episode+"/user-state"] = route{200, "unplayed.json"}
	if err := c.SetWatched(context.Background(), episode, false); err != nil {
		t.Fatal(err)
	}
	got := fake.requests()
	if string(got[0].body) != `{"played":true}` || string(got[1].body) != `{"played":false}` {
		t.Fatalf("bodies = %s, %s", got[0].body, got[1].body)
	}
}

// The server accepts unknown keys. Check the wire fields independently of
// playCreate so an implicit track selection or preference save fails here.
func decodePlayCreate(t *testing.T, body []byte) playCreate {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || fields["workId"] == nil || fields["positionMs"] == nil || fields["capabilities"] == nil {
		t.Fatalf("unexpected play fields: %s", body)
	}
	var sent playCreate
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatal(err)
	}
	return sent
}

// StartPlay sends the position and the player's capabilities, and resolves
// the play's media URLs, which are relative to /api/v1/.
func TestStartPlayFile(t *testing.T) {
	c, fake, base := testClient(t, map[string]route{"POST /plays": {201, "play_file.json"}})
	stream, err := c.StartPlay(context.Background(), episode, 730956*time.Millisecond, true)
	if err != nil {
		t.Fatal(err)
	}
	want := base + "/api/v1/plays/" + playFile + "/files/0"
	if stream.PlayID != playFile || stream.URL != want || stream.Start != 730956*time.Millisecond {
		t.Fatalf("stream = %+v", stream)
	}
	sent := decodePlayCreate(t, fake.requests()[0].body)
	if sent.WorkID != episode || sent.PositionMs != 730956 || len(sent.Capabilities.File.Containers) == 0 {
		t.Fatalf("start request = %+v", sent)
	}
	for _, v := range sent.Capabilities.Video {
		if strings.Join(v.Delivery, ",") != "file,stream" {
			t.Fatalf("video delivery = %v", v.Delivery)
		}
	}
	if strings.Join(sent.Capabilities.Video[1].HDR, ",") != "hdr10,hlg" {
		t.Fatalf("HEVC HDR = %v", sent.Capabilities.Video[1].HDR)
	}
	if sent.Capabilities.Subtitles[0].Codec != "webvtt" || sent.Capabilities.Subtitles[4].Codec != "hdmv_pgs_subtitle" {
		t.Fatalf("subtitle capabilities = %+v", sent.Capabilities.Subtitles)
	}
}

func TestStartPlayHLS(t *testing.T) {
	c, _, base := testClient(t, map[string]route{"POST /plays": {201, "play_hls.json"}})
	stream, err := c.StartPlay(context.Background(), episode, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if stream.URL != base+"/api/v1/plays/01a14d87-7637-70cf-8ea0-9b4e5599a774/hls/index.m3u8" || stream.Start != 730956*time.Millisecond {
		t.Fatalf("hls stream = %+v", stream)
	}
}

// A player without HLS says so, and the server sends files only.
func TestStartPlayWithoutHLS(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{"POST /plays": {201, "play_file.json"}})
	if _, err := c.StartPlay(context.Background(), episode, 0, false); err != nil {
		t.Fatal(err)
	}
	sent := decodePlayCreate(t, fake.requests()[0].body)
	for _, v := range sent.Capabilities.Video {
		if strings.Join(v.Delivery, ",") != "file" {
			t.Fatalf("video delivery = %v", v.Delivery)
		}
	}
	for _, a := range sent.Capabilities.Audio {
		if strings.Join(a.Delivery, ",") != "file" {
			t.Fatalf("audio delivery = %v", a.Delivery)
		}
	}
	for _, sub := range sent.Capabilities.Subtitles {
		if strings.Join(sub.Delivery, ",") != "file" {
			t.Fatalf("subtitle delivery = %v", sub.Delivery)
		}
	}
	if strings.Join(playerCapabilities.Video[0].Delivery, ",") != "file,stream" ||
		strings.Join(playerCapabilities.Audio[0].Delivery, ",") != "file,stream" ||
		strings.Join(playerCapabilities.Subtitles[0].Delivery, ",") != "file,stream" {
		t.Fatal("file-only play changed shared capabilities")
	}
}

// Refusals the user can act on read as sentences; the TUI shows them as
// they are.
func TestStartPlayRefusals(t *testing.T) {
	for _, tc := range []struct {
		status  int
		fixture string
		want    string
	}{
		{409, "problem_stream_limit.json", "Already playing on Living Room (Dune) and iPhone (Severance). Stop one to play here."},
		{503, "problem_transcode_busy.json", "The server's transcode disk is full."},
		{409, "problem_not_playable.json", "Can't play this here: its format can't be played or converted."},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			c, _, _ := testClient(t, map[string]route{"POST /plays": {tc.status, tc.fixture}})
			_, err := c.StartPlay(context.Background(), episode, 0, true)
			if !errors.Is(err, media.ErrPlaybackRefused) || err.Error() != tc.want {
				t.Fatalf("err = %v, want refusal %q", err, tc.want)
			}
		})
	}
}

func TestHeartbeatStopAndFallback(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{
		"PATCH /plays/" + playFile:              {204, ""},
		"POST /plays/" + playFile + "/stop":     {204, ""},
		"POST /plays/" + playFile + "/fallback": {201, "play_hls.json"},
	})
	ctx := context.Background()
	if err := c.ReportPlay(ctx, playFile, media.Progress{Position: 90 * time.Second, State: media.PlayPaused, SeekToFirstFrame: 350 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	next, err := c.FallbackPlay(ctx, playFile, 90*time.Second, "loading failed")
	if err != nil || next.PlayID == playFile || next.PlayID == "" {
		t.Fatalf("fallback = %+v, %v", next, err)
	}
	if err := c.StopPlay(ctx, playFile, 95*time.Second); err != nil {
		t.Fatal(err)
	}
	got := fake.requests()
	for i, want := range []string{
		`{"positionMs":90000,"state":"paused","seekToFirstFrameMs":350}`,
		`{"positionMs":90000,"code":"mediaSourceError","detail":"loading failed"}`,
		`{"positionMs":95000}`,
	} {
		if string(got[i].body) != want {
			t.Errorf("request %d body = %s, want %s", i, got[i].body, want)
		}
	}
}

// A heartbeat for a play that expired or an admin stopped is
// ErrItemNotFound, which the session reads as the play being gone.
func TestHeartbeatOnEndedPlay(t *testing.T) {
	c, _, _ := testClient(t, map[string]route{"PATCH /plays/" + playFile: {404, "problem_not_found.json"}})
	err := c.ReportPlay(context.Background(), playFile, media.Progress{State: media.PlayPlaying})
	if !errors.Is(err, media.ErrItemNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestNoFallbackLeft(t *testing.T) {
	c, _, _ := testClient(t, map[string]route{"POST /plays/" + playFile + "/fallback": {409, "problem_no_fallback.json"}})
	_, err := c.FallbackPlay(context.Background(), playFile, 0, "")
	if !errors.Is(err, media.ErrNoFallback) {
		t.Fatalf("err = %v", err)
	}
}

func TestUnauthorizedMapsToErrAuthFailed(t *testing.T) {
	c, _, _ := testClient(t, map[string]route{"GET /libraries": {401, "problem_unauthenticated.json"}})
	if _, err := c.Libraries(context.Background()); !errors.Is(err, media.ErrAuthFailed) {
		t.Fatalf("err = %v", err)
	}
}

func TestProbe(t *testing.T) {
	_, srv := newFakeKivo(t, map[string]route{"GET /server": {200, "server.json"}})
	if err := Probe(context.Background(), http.DefaultClient, srv.URL); err != nil {
		t.Fatalf("probe: %v", err)
	}
	_, other := newFakeKivo(t, map[string]route{})
	other.Config.Handler = http.NotFoundHandler()
	if err := Probe(context.Background(), http.DefaultClient, other.URL); err == nil {
		t.Fatal("a server without /api/v1/server probed as Kivo")
	}
}

// The device polls while the code waits (202), then gets a session token
// and looks up who signed in.
func TestDeviceCodeSignIn(t *testing.T) {
	polls := 0
	fake, srv := newFakeKivo(t, map[string]route{
		"POST /device-codes": {201, "device_code.json"},
		"GET /users/me":      {200, "users_me.json"},
	})
	fake.routes["POST /device-codes/poll"] = route{202, ""}
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/device-codes/poll") {
			polls++
			if polls == 2 {
				fake.mu.Lock()
				fake.routes["POST /device-codes/poll"] = route{201, "session.json"}
				fake.mu.Unlock()
			}
		}
		inner.ServeHTTP(w, r)
	})

	auth := NewAuthClient(srv.URL, nil)
	ctx := context.Background()
	dc, err := auth.StartDeviceCode(ctx, "kino on testhost", "kino-0123")
	if err != nil {
		t.Fatal(err)
	}
	if dc.Code != "F5WUFZ" || dc.secret != "device-secret" || dc.interval != 2*time.Second {
		t.Fatalf("device code = %+v", dc)
	}
	dc.interval, dc.expires = time.Millisecond, time.Now().Add(time.Minute)
	creds, err := auth.WaitForDeviceCode(ctx, dc)
	if err != nil {
		t.Fatal(err)
	}
	if creds.Token != "app-session-token" || creds.Username != "viewer" || creds.UserID == "" {
		t.Fatalf("credentials = %+v", creds)
	}
	got := fake.requests()
	if string(got[0].body) != `{"name":"kino on testhost","kind":"app","clientId":"kino-0123"}` {
		t.Fatalf("start body = %s", got[0].body)
	}
}

func TestDeviceCodeDeniedOrExpired(t *testing.T) {
	for status, want := range map[int]error{http.StatusForbidden: errDeviceCodeDenied, http.StatusGone: errDeviceCodeExpired} {
		_, srv := newFakeKivo(t, nil)
		srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
		auth := NewAuthClient(srv.URL, nil)
		_, err := auth.WaitForDeviceCode(context.Background(), DeviceCode{secret: "s", interval: time.Millisecond})
		if !errors.Is(err, want) {
			t.Errorf("%d: err = %v, want %v", status, err, want)
		}
	}
}

// A work's synopsis is on its detail only.
func TestGetSummaryReadsWorkDetail(t *testing.T) {
	const movie = "01a1227b-2659-73c4-bfe5-6a8ae96b4000"
	c, fake, _ := testClient(t, map[string]route{"GET /works/" + movie: {200, "work_detail.json"}})
	text, err := c.Summary(context.Background(), movie)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "A suburban man") {
		t.Fatalf("summary = %q", text)
	}
	if r := fake.requests()[0]; r.method != "GET" || r.query != "" {
		t.Fatalf("request = %s %s?%s", r.method, r.path, r.query)
	}
}

func TestPlaylists(t *testing.T) {
	c, fake, _ := testClient(t, map[string]route{"GET /lists": {200, "lists.json"}})
	pls, err := c.Playlists(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pls) != 3 {
		t.Fatalf("playlists = %d, want 3", len(pls))
	}
	if !pls[0].BuiltIn || pls[0].Smart || pls[0].Title != "Watchlist" || pls[0].ItemCount != 3 {
		t.Fatalf("watchlist = %+v", pls[0])
	}
	if pls[1].BuiltIn || pls[1].Smart || pls[1].Title != "Weekend Picks" || pls[1].ItemCount != 2 {
		t.Fatalf("manual list = %+v", pls[1])
	}
	if pls[2].BuiltIn || !pls[2].Smart || pls[2].Title != "Unwatched 80s" || pls[2].ItemCount != 14 {
		t.Fatalf("smart list = %+v", pls[2])
	}
	if q := fake.requests()[0].query; q != "previews=true" {
		t.Fatalf("query = %q, want previews=true", q)
	}
}

func TestPlaylistItemsPaginatesMixedWorks(t *testing.T) {
	const listID = "01a15000-0000-7000-8000-000000000001"
	prev := listWorksPageSize
	listWorksPageSize = 2
	t.Cleanup(func() { listWorksPageSize = prev })

	fake, srv := newFakeKivo(t, map[string]route{
		"GET /lists/" + listID + "/works": {200, "list_works_page1.json"},
	})
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("offset") == "2" {
			fake.mu.Lock()
			fake.routes["GET /lists/"+listID+"/works"] = route{200, "list_works_page2.json"}
			fake.mu.Unlock()
		}
		inner.ServeHTTP(w, r)
	})
	c := NewClient(srv.URL, "tok", nil)
	c.api.RetryDelay = 0

	items, err := c.PlaylistItems(context.Background(), listID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	movie, ok := items[0].(*media.Item)
	if !ok || movie.Type != media.TypeMovie || movie.Title != "The 'Burbs" {
		t.Fatalf("item[0] = %#v", items[0])
	}
	show, ok := items[1].(*media.Show)
	if !ok || show.Title != "The 'Burbs" || show.UnwatchedCount != 8 {
		t.Fatalf("item[1] = %#v", items[1])
	}
	ep, ok := items[2].(*media.Item)
	if !ok || ep.Type != media.TypeEpisode || ep.ShowTitle != "The 'Burbs" || ep.SeasonNum != 1 || ep.EpisodeNum != 1 {
		t.Fatalf("item[2] = %#v", items[2])
	}
	reqs := fake.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if reqs[0].query != "kind=movie&kind=series&kind=episode&limit=2&offset=0" ||
		reqs[1].query != "kind=movie&kind=series&kind=episode&limit=2&offset=2" {
		t.Fatalf("queries = %q, %q", reqs[0].query, reqs[1].query)
	}
}

func TestPlaylistMutations(t *testing.T) {
	const (
		createdID = "01a15000-0000-7000-8000-000000000004"
		movieID   = "01a12226-652c-73a4-a643-b38ce4d0889a"
	)
	c, fake, _ := testClient(t, map[string]route{
		"POST /lists":                                      {201, "list_created.json"},
		"POST /lists/" + createdID + "/works":              {204, ""},
		"DELETE /lists/" + createdID + "/works/" + movieID: {204, ""},
		"DELETE /lists/" + createdID:                       {204, ""},
	})
	ctx := context.Background()

	// Empty list creation makes one POST.
	if err := c.CreatePlaylist(ctx, "Sci-Fi Queue", ""); err != nil {
		t.Fatal(err)
	}
	// Create with initial work creates then adds.
	if err := c.CreatePlaylist(ctx, "Sci-Fi Queue", movieID); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveFromPlaylist(ctx, createdID, movieID); err != nil {
		t.Fatal(err)
	}
	if err := c.DeletePlaylist(ctx, createdID); err != nil {
		t.Fatal(err)
	}

	got := fake.requests()
	if len(got) != 5 {
		t.Fatalf("requests = %d, want 5", len(got))
	}
	if string(got[0].body) != `{"name":"Sci-Fi Queue"}` ||
		string(got[1].body) != `{"name":"Sci-Fi Queue"}` ||
		string(got[2].body) != `{"workId":"`+movieID+`"}` ||
		len(got[3].body) != 0 ||
		len(got[4].body) != 0 {
		t.Fatalf("unexpected mutation bodies: %+v", got)
	}
}

func TestCreatePlaylistNameTaken(t *testing.T) {
	c, _, _ := testClient(t, map[string]route{"POST /lists": {409, "problem_name_taken.json"}})
	err := c.CreatePlaylist(context.Background(), "Watchlist", "")
	if err == nil || err.Error() != "a list with that name already exists" {
		t.Fatalf("err = %v, want friendly duplicate-name error", err)
	}
}

func TestPlaylistConflictSurfacesDetail(t *testing.T) {
	const (
		smartID = "01a15000-0000-7000-8000-000000000003"
		movieID = "01a12226-652c-73a4-a643-b38ce4d0889a"
	)
	c, _, _ := testClient(t, map[string]route{
		"POST /lists/" + smartID + "/works": {409, "problem_conflict.json"},
	})
	err := c.AddToPlaylist(context.Background(), smartID, movieID)
	if err == nil || err.Error() != "Smart lists cannot be modified directly." {
		t.Fatalf("err = %v, want server detail message", err)
	}
}

func TestCreatePlaylistPartialFailureExplainsCreatedList(t *testing.T) {
	const (
		createdID = "01a15000-0000-7000-8000-000000000004"
		movieID   = "01a12226-652c-73a4-a643-b38ce4d0889a"
	)
	c, _, _ := testClient(t, map[string]route{
		"POST /lists":                         {201, "list_created.json"},
		"POST /lists/" + createdID + "/works": {404, "problem_not_found.json"},
	})
	err := c.CreatePlaylist(context.Background(), "Sci-Fi Queue", movieID)
	if err == nil || !strings.Contains(err.Error(), `created list "Sci-Fi Queue"`) {
		t.Fatalf("err = %v, want partial-failure context", err)
	}
}

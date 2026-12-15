# Kivo

Kivo is the third server type, after Plex and Jellyfin. Its catalog maps onto
kino's columns directly, but its playback doesn't fit the pull-a-URL model the
other two use. This note records how kino fits Kivo and what was checked
against a real server.

Kino targets the coordinated API change in Kivo `e58ddb36` (#386). Update
the server and Kino together. The HTTP prefix remains `/api/v1` even though
the library query and device sign-in fields changed.

## Playback sessions

A Kivo play is something the server keeps:

- `POST /plays` takes the work, a position and the client's capabilities. It
  returns the play's ID and its media (`file` parts with range requests, or a
  `stream` HLS playlist at `url`), relative to `/api/v1/`. The play ID in
  those URLs is their credential, so the player needs no auth header.
- `PATCH /plays/{id}` is the heartbeat: every 10 s, and on pause, seek and end.
- A transcoded HLS play with no heartbeat **and** no media request for 2
  minutes expires, and its media URLs stop working. Direct-file plays move into
  a 12-hour dormant lease on Kivo after 2 minutes idle (waking on the next media
  request or heartbeat), while `kino play-session` keeps active Now Playing,
  resume-point sync, and automatic transcode fallback working.
- `POST /plays/{id}/stop` saves the position. `POST /plays/{id}/fallback`
  retries a play the player couldn't open as a full transcode, once.

Kino leaves track selection to Kivo and the external player. It omits
`saveForSeries` on both start and heartbeat requests, so watching an episode
does not overwrite saved series preferences.

### How kino follows a play

`player.Starter.StartPlay` returns a `media.Stream`: the stream URL, the start
position and, for a server that keeps plays, a `PlayID`. Plex and Jellyfin
return a single URL with no ID and launch as before. A stream with an ID goes to
`kino play-session`, a hidden subcommand. It takes the stream as JSON on stdin
and lives as long as the player, whether or not the TUI is still running. It:

1. launches the player, giving mpv, IINA and Celluloid an IPC socket
   (`--input-ipc-server`) in a directory whose socket paths fit the unix limit;
2. watches `time-pos` and `pause`, plus the `seek`, `playback-restart` and
   `end-file` events. It reports at the first position, every 10 s, on pause and
   resume, after a seek (with the time to its first frame), and at the end;
3. on `end-file` with an error before any position, asks for one fallback
   with mpv's `file_error` and relaunches on the new play;
4. on the player's exit or a signal, stops the play with the last position.
   A play the server ended (a heartbeat `404`: expired, or stopped by an
   admin) is left alone.

The TUI waits up to 10 s for the session to say the play is **playing** or has
failed, so a refusal such as a failed fallback shows in the footer instead of
"Launched". After 10 s it stops waiting. It never kills the session, because
that would orphan a running player.

A player without IPC (VLC, PotPlayer) still gets a play kept alive by heartbeats
that repeat the start position, and is stopped there, so the resume point stays
where it was. A launch that can't be followed at all (`open -a`) relies on the
server's idle lease.

The first mpv socket ran 114 bytes in a long runtime directory, and mpv failed
to create it. The session now picks the first of `XDG_RUNTIME_DIR`, the temp
dir and `/tmp` that fits.

### What kino declares

Containers `mkv mp4 webm avi ts mov`, HLS, video `h264 hevc av1 vp9` up to
10-bit with HDR10 and HLG, audio `aac ac3 eac3 opus flac mp3 truehd dts`, and
subtitles `webvtt subrip ass mov_text hdmv_pgs_subtitle dvd_subtitle`. Dolby
Vision is left out, because how a DV-only stream looks depends on the player's video output, so the server decides. A file the
player still can't open takes the fallback path.

Capabilities use `file.containers`, per-codec `delivery` lists and `hdr`
for video ranges. Only WebVTT is declared as a streamed subtitle; the other
subtitle codecs are read inside files. External subtitle delivery and file
track selection are left undeclared because kino doesn't apply the server's
track choices to the player.

PotPlayer can't open Kivo's HLS (fragmented MP4) and answers "failed to
connect", so a play for it declares only `file` delivery on every codec.
A work that requires streamed delivery is refused rather than sent as a
stream PotPlayer can't open.

## Catalog

| kino | Kivo |
| --- | --- |
| libraries | `GET /libraries`: `movies` and `shows`. `audiobooks` and `videos` (folders of loose videos) have no columns in kino and are left out. |
| movies, shows | `POST /works/query` with `libraryId`, `query.kinds`, `offset` and `limit`. The total comes on the first page only, and `Catalog.LibraryItems` retains it for later pages. |
| seasons, episodes | `GET /works/{id}/children`; episode metadata uses `seasonNumber`. |
| lists | `GET /lists?previews=true` (Watchlist, manual lists, and smart lists), `GET /lists/{id}/works` (paginated, `movie`, `series`, `episode`), `POST /lists`, `POST /lists/{id}/works`, `DELETE /lists/{id}/works/{workId}`, `DELETE /lists/{id}`. |
| mark played, unplayed | `PATCH /works/{id}/user-state {played}` |
| synopsis | Episodes: `episode.overview` in a season's children. Movies and shows: `GET /works/{id}`, while the inspector is open. |

Kivo's cards leave out the synopsis, because its own clients show it only on a
detail page. kino asks for a movie's or show's once the selection rests for
150 ms under an open inspector (`catalog.SummaryBackend`), and remembers it,
or that there is none, for the session.

A series card carries its unplayed count but not its episode or season count.
`Show.EpisodeCount` stays zero, meaning unknown. The watch roll-up no longer
clamps the unwatched count to a zero episode count, which made a show look
watched after one episode, and the inspector shows "Unwatched episodes: N"
for such a show. If Kivo adds `episodeCount` to the series card, the full
progress line comes back with no kino change.

Kino requests previews because Kivo only returns smart-list counts with
that flag. It reads `workCount` and loads the full list separately when opened.

Kivo exposes the user's Watchlist (`builtIn`), manual lists, and smart lists
(`kind == "smart"`) through `catalog.Backend`. Lists can hold movies,
TV shows, and episodes: shows can be drilled into directly from a list and
added/removed via `Space` or `x`. Smart lists are browseable and deletable,
rendered with `✦`, excluded from the `Space` membership modal, and refuse
per-item removal. Watchlist is protected from deletion. Empty list creation
(`n`) creates a manual list directly; creating with an item (`Space` ->
`Create new`) creates the list and then adds the work.

## Sign-in

`GET /api/v1/server` (signed out) detects Kivo. It is probed before Jellyfin
and Plex because it is the most specific check. Sign-in uses a device code:
`POST /device-codes {name: "kino on <host>", kind: app, clientId: device_id}`,
with no platform; the API accepts platform identity through request headers.
kino prints the `/link` URL and code, polls every `pollIntervalSeconds` seconds, and reads
`/users/me` for the user ID and name. A denied code (`403`) or an expired one
(`410`) ends the setup with that reason.

## Errors

Playback refusal problem codes become `media.RefusedError` (or
`media.ErrNoFallback`), and list conflict codes become plain user-facing errors:

| Server | User sees |
| --- | --- |
| `409 streamLimit` | Already playing on Living Room (Dune) and iPhone (Severance). Stop one to play here. |
| `503 transcodeBusy` | The server is busy transcoding. Try again in a minute. / The server's transcode disk is full. |
| `409 notPlayable` | Can't play this here: *reason in words*. |
| `409 noFallback` | playback failed and the server has nothing else to try |
| `409 nameTaken` | a list with that name already exists |
| `409 conflict` | server `detail` message (when provided) |

Play URLs are redacted in logged player arguments, and the session doesn't
log play IDs.

## How it was checked

- **Fixtures** in `internal/mediaserver/kivo/testdata` were recorded from a
  real server (Kivo `a7edf8d3`), trimmed and scrubbed, then adapted to the
  API at `e58ddb36`. These adapted fixtures are contract-checked,
  not new live-server recordings. The streamLimit, transcodeBusy, noFallback,
  nameTaken, conflict and 401 problem documents, the approved session, and the
  list fixtures (`lists.json`, `list_created.json`, `list_works_page*.json`)
  were written from the spec.
- **Contract:** the tests' fake server checks every request the client sends,
  and every fixture it replays, against Kivo's `openapi.yaml` using
  kin-openapi. The Kivo repository is private, so the spec is read from a
  compatible sibling checkout (`../kivo`). If it is missing or predates
  `libraryId`, the fixture tests still run and `TestSpecLoads` reports a skip.
  Set `KIVO_OPENAPI` to require a specific spec. An invalid path or incompatible
  contract then fails the suite.

  ```sh
  KIVO_OPENAPI=/path/to/kivo/server/internal/api/openapi.yaml go test -count=1 ./internal/mediaserver/kivo
  ```
- **Lifecycle:** session tests run a scripted fake mpv on a real unix socket
  with a controlled clock. They cover the normal run, connecting after the
  first frame, pause, seek timing, end, one fallback then a stop, no fallback
  left, a play the server ended, a signal, a blind player and a failed launch.
- **Original live-server verification**, with mpv 0.41 (before the API update):
  - setup detected Kivo and approved the device code;
  - the TUI listed only the video libraries;
  - resuming an episode showed `kino on <host>` in Now playing, with the
    position advancing every 10 s;
  - a 2.5-minute pause kept the play alive;
  - a seek's time to first frame reached the play's diagnostics;
  - quitting mpv ended the play with mpv's last position as the resume
    point, and kino resumed there when restarted;
  - a movie whose file is missing on disk failed in mpv (HTTP 500), took one
    fallback, and its refusal reached the TUI's footer.

## Known gaps

- After a play, the TUI shows the resume point from its cached list until the
  list revalidates (restart, or `r`). Resuming again before that starts from
  the older point. Plex and Jellyfin have the same gap, but there the server
  never learned the new position anyway.
- External subtitle choices in Kivo's `tracks` aren't passed to the player.
  File plays use the player's own track defaults; streamed plays carry the
  server's selected audio and subtitles, burning subtitles in when needed.
- IPC is unix-socket only. Windows players, including a Windows mpv under WSL,
  run blind.

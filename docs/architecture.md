# Application architecture

Start in `cmd/kino/main.go`. After handling the version flags, Kino selects one of three paths.

- `runBrowser` signs in if needed, builds the app, and starts the Bubble Tea model in `internal/tui/model.go`.
- `runMenuCommand` in `cmd/kino/menu.go` uses the saved login to list, pick, or play media and print stream URLs.
- `runPlaySession` tracks playback in a child process that can outlive the browser or menu command that started it.

The browser and menu share `newApp` in `cmd/kino/app.go`. It passes one server client from `server.go` to both `catalog.New` and `player.New`. The session child only needs the player and its server client.

The arrows below show runtime calls.

```mermaid
flowchart LR
    UI["Bubble Tea model (internal/tui)"] -->|tea.Cmd| Catalog["Catalog + disk cache (internal/catalog)"]
    Catalog --> Backend["Plex / Jellyfin / Kivo (internal/mediaserver/...)"]
    Catalog -->|typed items / error| UI
    UI --> Search["In-memory search index (internal/search)"]
    UI -->|Play| Player["External player + play-session (internal/player)"]
```

## Finding the code

| Task | Start here |
| --- | --- |
| Follow a library read | `internal/catalog/backend.go` defines the server contract. `catalog.go` checks freshness and `pagination.go` fetches pages from the adapter’s `client.go`. |
| Trace playlist writes | `internal/catalog/writes.go` updates the cache after calling the server adapter’s `playlists.go`. |
| Follow a key press | `internal/tui/model.go` dispatches messages to `input.go`. Opening the selection continues in `navigation.go`. |
| Change sorting | `internal/tui/sort.go` defines fields, defaults, and comparisons. `sort_modal.go` handles the picker. `list_column.go` applies the choice to the visible rows. |
| Change a menu command | `cmd/kino/menu.go` handles flags, selection, and playback. `internal/menu` formats labels and picks the next episode. |
| Support a launcher | `cmd/kino/launcher.go` detects menu programs, builds arguments, and runs the picker. `internal/player/launcher.go` starts the media player. |

## Responsibilities

- **TUI (`internal/tui`):** Miller-column navigation, selection, filtering,
  sorting, modal overlays, inspector rendering, and footer notices. The TUI does
  no HTTP, disk I/O, pagination, or cache patching: it reads cached lists
  synchronously from `Catalog` for instant display and fires normal `tea.Cmd`s
  for server fetches and mutations.
- **Media (`internal/media`):** shared domain entities (`Library`, `Show`,
  `Season`, `Item`, `Playlist`), watch-status semantics, playback stream types,
  and sentinel errors.
- **Catalog (`internal/catalog`):** typed media browsing and mutations
  (`Libraries`, `LibraryItems`, `Seasons`, `Episodes`, `Playlists`,
  `PlaylistItems`, `Summary`, `SetWatched`, playlist CRUD, and `PlaylistMemberships`)
  backed by a single-mutex in-memory + atomic-JSON disk cache under
  `catalog.CacheDir`.
- **Backend adapters (`internal/mediaserver/...`):** shared HTTP transport,
  retries, error mapping, and metadata normalizers live in `internal/mediaserver`;
  server protocols, DTOs, and mappers live in `plex`, `jellyfin`, and `kivo`.
  Server wiring and auto-detection live in `cmd/kino`.
- **Search (`internal/search`):** pre-tokenized in-memory title index and
  word-level fuzzy + subsequence matcher used by both global search (`f`) and
  in-column filtering (`/`). Both rank by score, title length in runes, then
  input order. Both return the matched rune positions for highlighting. Local filters map ranked titles back to the sorted column.
  The global index stores display fields and IDs. Opening a result
  selects the current catalog item, so watch updates need no reindexing.
- **Menu (`internal/menu`):** dmenu/rofi/fuzzel/vicinae line formatting,
  disambiguation, and next-unwatched-episode selection for launcher mode
  (`kino menu`, `kino play`, `kino url`, `kino pick`).
- **Playback (`internal/player`):** player detection, argument assembly, and
  process launch. Plex and Jellyfin launch detached directly; Kivo tracked plays
  spawn `kino play-session`, which follows mpv-family players over IPC to report
  progress/stop and fall back to transcoding if direct play fails before its
  first frame. Until the session process starts, the parent is responsible
  for stopping a tracked play if launch fails or is canceled. After startup,
  the child owns cleanup even if the parent stops waiting.
- **Backend capabilities:** every server implements the playlist methods on
  `catalog.Backend` and reports whether it accepts shows as playlist entries.
  Only Kivo accepts shows. On-demand synopses (`catalog.SummaryBackend`) and
  play tracking (`player.Tracker`) remain optional.

## Caching, freshness, and offline behavior

- **Persistence:** one atomically-replaced JSON file per cache key (`0600`
  permissions) under a per-server/per-user hashed directory. Multiple `kino`
  processes (e.g. the TUI and `kino menu`) share the directory without file
  locks. Memory-only mode (`cacheDir == ""` or an unwritable directory) is the
  automatic fallback. Opening the cache removes any leftover `kino.db` file from
  older BoltDB versions.
- **Freshness (`5m`):** non-forced reads (`Libraries`, `LibraryItems`,
  `Seasons`, `Episodes`, `Playlists`, `PlaylistItems`) return cached items when
  younger than 5 minutes (and matching `Library.UpdatedAt` when the server
  provides one).
- **Timeouts:** paginated library fetches use a 10-minute deadline; all other
  catalog reads and mutations use a 30-second deadline.
- **Offline fallback:** failed refreshes never discard cached items; columns and
  the inspector keep showing cached content alongside a retry hint (`r`), and
  authentication failures (`media.ErrAuthFailed`) raise a persistent logout
  alert.

## TUI data flow and feedback

- **Instant cache paint:** `tui.New` populates the root library list, counts,
  and global search index from `CachedLibraries` / `CachedLibraryItems` /
  `CachedPlaylists` before `Init()` starts refreshing from the server. Drilling
  into any column paints from `Cached*` immediately before issuing its `tea.Cmd`.
- **Shared library sync:** if startup sync is already fetching a library (or
  playlists) when the user opens it, the open column attaches to that in-flight
  load instead of issuing a duplicate server fetch.
- **Direct column state:** each `listColumn` owns its own items, cursor, sort,
  and filter, and holds a `*loadState` pointer (shared directly with
  `libraryStatus` for libraries and playlists, or column-owned for seasons,
  episodes, and playlist items). Stale responses from superseded loads are
  ignored via monotonic `loadID`; delayed spinners appear after 200 ms so quick
  loads never flash.
- **Navigation pruning:** when a parent list refreshes and removes an item that
  opened a child column, orphaned columns are popped and an alert explains why.

### Footer and help

`Model.actions()` returns the shortcuts for the current selection in priority
order. Help shows the full set. The footer aligns up to two hints under Libraries and drops
whole hints as space runs out. Activity counts come from the current frame.
Refresh completion appears beside the library or column it belongs to.

Return `m.footer.show(kind, text)` for a message or `m.footer.report(scope, err)`
for an operation failure. Batch the returned command with any other work.
The footer owns the single notice slot and its expiry timer. Info and success
last three seconds. Errors take precedence for six seconds. Alerts persist
until Esc or another alert. Cancellation is silent and authentication failures
become alerts. An older timer cannot clear a newer notice.

## Mutations

- **`SetWatched`:** sends the update to the server and patches the exact known
  cache keys (the item's library/libraries, `seasons:<showID>`,
  `episodes:<parentID>`, and cached playlists), rolling up `UnwatchedCount` on
  parent shows and seasons when an episode's watched flag flips. On success, the
  TUI refreshes open columns synchronously from the local cache. On failure,
  affected cache keys are expired (keeping items for offline display while
  forcing the next read to fetch fresh) and the active column reloads.
- **Playlists (`CreatePlaylist`, `AddToPlaylist`, `RemoveFromPlaylist`,
  `DeletePlaylist`):** apply the remote write and expire the cached playlist
  list (and affected playlist's items); the TUI then reloads playlists and any
  open playlist column. Playlist items are `[]media.ListItem` (movies, episodes,
  and TV shows on Kivo); smart lists (`Smart: true`) are browseable read-only
  for membership and skipped by `PlaylistMemberships`, while built-in lists
  (`BuiltIn: true`, e.g. Kivo Watchlist) cannot be deleted.
- **`PlaylistMemberships`:** fetches editable playlists in server order and checks
  membership with up to four concurrent requests. Each result pairs a playlist
  with its membership flag. The modal tracks original and edited values by row.
  If any check fails, the modal reports the error and shows no partial results.

## Verification

Run `go test -race ./...`, `go vet ./...`, and `go build ./cmd/kino`.

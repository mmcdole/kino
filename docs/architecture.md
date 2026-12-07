# Application architecture

Kino uses one path for collection data: TUI command → catalog → backend →
scoped TUI result. Libraries, movies, shows, mixed collections, seasons,
episodes, playlists, and playlist items follow this path.

```mermaid
flowchart LR
    UI["Bubble Tea model"] -->|request + context| Cmd["Asynchronous command"]
    Cmd --> Catalog["Catalog (+ disk cache)"]
    Catalog --> Backend["Plex / Jellyfin / Kivo adapter"]
    Catalog -->|cached / progress / final| Cmd
    Cmd -->|scoped message| UI
    UI -->|accepted library state| Search["In-memory search index"]
```

## Responsibilities

- **TUI (`internal/tui`):** navigation, selection, filtering, sorting, modal
  state, and presentation. Its consumer interfaces expose application
  operations. Update does not decode the disk cache, persist changes, or
  perform network I/O; global search queries the pre-tokenized in-memory index
  synchronously. View renders state; layout belongs to Update. Inspector
  selection is reconciled after every model update, including filtering that
  changes the item without moving its index.
- **Media (`internal/media`):** entity identity, metadata, and watch-state
  semantics. Collection consumers require only identity and title. TUI
  presenters supply formatting, navigation affordances, and sort metadata.
- **Catalog (`internal/catalog`):** collection identity (`Collection`
  constructors), unified `State` returned by `Load` and pushed through
  `Updates`, local `Cached` reads, cache freshness, shared fetches, pagination,
  deadlines, direct remote writes (`SetWatched`, `CreatePlaylist`,
  `AddToPlaylist`, `RemoveFromPlaylist`, `DeletePlaylist`), `CheckPlaylists`,
  and internal disk persistence. A `Collection` identifies a collection and its
  ancestry; the optional server version is separate from identity. Persistence
  stores one atomically-replaced JSON file per collection key (with `0600`
  permissions) under `catalog.CacheDir` so multiple kino instances can share
  the directory without file locks; memory-only mode (`cacheDir == ""` or
  unwritable directory) is the fallback. Hot reads are served from memory after
  the initial cold disk decode, and fetch commits write through to disk with
  payload, fetch time, and server version written together.
- **Backend adapters (`internal/mediaserver/...`):** shared HTTP transport,
  retries, error classification, and metadata normalizers live in
  `internal/mediaserver`; protocol details, DTO conversion, and headers live in
  `plex`, `jellyfin`, and `kivo`. Server construction and type detection live in
  `cmd/kino`. Writes are not automatically retried. Plex identity discovery
  happens lazily within the playlist write that needs it.
- **Search index (`internal/search`):** pre-tokenized library titles ordered by
  revision. Queries run synchronously against the currently available library
  list using the same word-level fuzzy + subsequence matcher as in-column `/`
  filtering.
- **Playback (`internal/player`):** starting the play, a 15-second operation
  deadline, cancellable player discovery, and process launch. Launched players
  have independent lifetimes. A play the server keeps (Kivo's, which expire
  without heartbeats) goes to a `kino play-session` process instead, which
  lives as long as the player: it follows mpv-family players over their IPC
  socket, reports progress every 10 seconds and on pause, seek and end, falls
  back to a transcode once when the player fails before playing, and stops the
  play with its last position. Plex and Jellyfin keep no plays and are launched
  directly.
- **Optional backend capabilities:** mixed libraries (`catalog.MixedBackend`),
  playlists (`catalog.PlaylistBackend`), on-demand synopses
  (`catalog.SummaryBackend`), and play reporting (`player.Tracker`) are
  interfaces a backend implements or doesn't; the TUI hides playlist rows and
  actions for a server without them.

## Requests and ownership

The catalog owns the current state of every collection: the latest snapshot,
whether a server request is in flight, pagination progress, and the last error.
It publishes changes through `Updates`, which returns the newest complete state
of each collection that changed since the previous call. Because every state is
complete, a consumer keeps only the latest one and never depends on ordering or
on intermediate states it skipped. The TUI runs one listener command that feeds
published states into the model.

Every UI load has an owner and a monotonically increasing request ID. Foreground
views and background synchronization have separate owners, allowing both to
subscribe to the same catalog fetch. A request's context is its subscription:
modal dismissal, navigation, and request replacement cancel it. A load's result
message only reports its own error or persistence warning; content, activity and
errors shown in columns come from published state.

Catalog fetches are shared per collection. A refresh or mutation supersedes older
work. Still-interested subscribers join replacement work, while removing the last
subscriber cancels the fetch. An obsolete fetch cannot persist or publish after
its replacement.

Cold cache reads and decoding run outside the catalog mutex. The catalog
registers a collection before reading and checks its revision after decoding;
an intervening commit discards that observation and repeats the read. Once
loaded into memory, subsequent reads serve the accepted snapshot directly.
Cache writes and mutation reconciliation are ordered by a separate commit lock,
so refresh and mutation ordering also governs persistence while cache hits
never wait on a disk write.

Snapshots carry per-collection revisions. The catalog only publishes a snapshot
newer than the one it last published, so the state a consumer holds is always the
newest committed data.

Opening a column projects the retained snapshot immediately, then starts a catalog
request to check freshness. A state with an unchanged revision updates feedback
without rebuilding column content or the search index. Columns retain their own
cursor, sort, filter, and scroll state while navigation changes the focused column.

A published snapshot records whether it was validated against the server: count
validation can reuse a cached payload, while a pure cache hit cannot clear a
previous network error.

## Freshness and offline behavior

| Policy | Behavior |
| --- | --- |
| `UseCache` | Return a fresh cached entry, or show stale cached data while fetching; join existing work. |
| `Revalidate` | Check the server even with fresh data. Library item lists younger than a day may use a count check. |
| `Refresh` | Supersede active work and fetch a complete replacement. Retain the old items until success. |

Every collection has a five-minute maximum cache age for browsing, checked on
access, so opening a view after that refreshes its watch state. Background
revalidation of a library trusts its item list for up to a day when the item
count and server version still match, so startup does not download every library
again. A count check, local watch patch, or cache read never renews the fetch
timestamp. There is no periodic polling while a view sits idle; explicit refresh
is available.

A failed refresh preserves usable cached data and returns the error with it.
Authentication failures retain their classification and produce a persistent
sign-in alert. Cancellation is silent; deadlines and other failures are visible.
A missing collection is not returned as a successful cached result. A successful
fetch whose cache write fails remains usable and carries a persistence warning.

Library-content fetches have a ten-minute deadline to accommodate pagination;
other collection requests and catalog mutations have thirty seconds. Caller
cancellation and the catalog lifetime also bound all operations.

## UI feedback

| Situation | Presentation |
| --- | --- |
| Initial load without a snapshot | Column opens immediately; network spinner appears after 200 ms |
| Refresh with a snapshot, including an empty one | Items remain usable; network spinner appears after 200 ms |
| Failed initial load | Failure message and retry hint |
| Failed refresh | Retained items and persistent column retry hint |
| Background library or playlist load | Delayed row spinner and aggregate footer activity; progress in inspector |
| Playback or mutation pending | Footer pending indicator until completion |
| Playlist membership loading | Immediate loading modal; Escape cancels it |

Counts describe the last complete snapshot and never double as download progress.
With `ui.show_library_counts` enabled, known counts (including zero) remain visible
in library rows. With it disabled, counts never flash during or after a load.
The inspector uses the same summary and labels progress separately. Failed refreshes
retain the summary and a retry hint; a cache hit alone cannot clear the error.

Collection feedback combines the accepted snapshot with all active subscribers.
Columns, library rows, and inspector summaries receive the same feedback value.
Initial loading, refreshing, and failure presentation are derived from pending
requests, content availability, and errors; content replacement does not complete
a request.

Routine reads and background completion are silent: there is no temporary library
success checkmark or count-expiry timer. Indicator space is reserved to keep titles
stationary. Delayed indicator messages name the server attempt they belong to, so quick
loads and canceled requests cannot flash a spinner afterward.

One subscriber finishing cannot clear another subscriber's loading indication.
Authoritative parent changes preserve selection by identity where possible and
close orphaned navigation branches. Removed libraries lose their subscriptions
and sync status, so late responses cannot recreate them.

## Writes and shutdown

Catalog serializes remote writes (`SetWatched`, `CreatePlaylist`,
`AddToPlaylist`, `RemoveFromPlaylist`, `DeletePlaylist`) and reconciles before
returning `WriteResult`. Watch updates patch every cached entry on disk and in
memory that contains the item or its show and season, and adjust parent counters
once; the rollup rules live in `media.WatchChange`. Only the patched collections
are revised and published, including show and season parents, so the TUI never
infers watch changes from open columns. If the remote write failed, everything
in scope (and any matching persisted disk entries) is expired and scheduled for
revalidation; if only the write-through disk update failed, in-memory entries
are still patched and the cache error is returned as `Warning`. Playlist writes
expire affected entries while retaining offline fallbacks. Uncertain or partial
remote writes return errors and affected collections for revalidation.
Persistence failures remain explicit.

`CheckPlaylists` uses up to four workers and verifies every displayed checkbox.
If any playlist check fails, the modal receives an error instead of an editable
map that would mistake unknown for absent.

On shutdown, contexts are canceled and catalog operations are drained, including
reconciliation after canceled writes. Logout clears the cache (`catalog.ClearCache`)
only after that drain completes.

## Storage and backend constraints

Each server/user pair gets a hashed subdirectory under the OS cache root holding
one atomically-replaced JSON file per collection key (`0600` permissions).
Opening the cache cleans up any leftover `kino.db` file from older BoltDB
versions. Offline browsing requires persisted snapshots for the selected server
and user.

Backend capability differences, including Plex's inability to create empty
playlists, are reported by the adapters. The application does not negotiate
backend capabilities.

## Verification

Regression tests cover fetch supersession, commit fencing, subscriber cancellation,
shutdown draining, cache-write failure, freshness, uncertain mutations, membership
errors, typed columns, scoped UI responses, modal cancellation, loading states, and
search revisions. Backend tests exercise the same error contract through local
HTTP servers. A TUI integration test uses the real catalog and disk cache through
cached loading, shared refresh, mutation, offline fallback, and reopening.
Reconciliation tests cover mutations before queued load results, navigation during
watch updates, inspector selection, duplicate revisions, and recovery failures.
Concurrency tests cover independent cache reads and mutation fencing during decoding.

Run `go test -race ./...`, `go vet ./...`, and `go build ./cmd/kino`.
Use `go test ./internal/catalog -run '^$' -bench BenchmarkCachedLibraries -benchmem`
to measure parallel cached-load throughput for small and large snapshots.

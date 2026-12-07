// Package catalog owns collection state, disk caching, freshness, shared
// server fetches, pagination, and remote writes reconciled with the cache.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// Catalog owns every collection's cached entry, server fetch, and published
// state, and applies writes to the server and the local cache.
type Catalog struct {
	backend        Backend
	playlists      PlaylistBackend // nil when the server has none
	summaryBackend SummaryBackend  // nil when listings carry summaries
	disk           diskStore       // nil in memory-only mode
	ctx            context.Context
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	mu             sync.Mutex // request ownership and revisions; never held across I/O
	commit         sync.Mutex // orders disk writes: fetch commits and write reconciliation
	writes         chan struct{}
	collections    map[string]*trackedCollection
	changed        map[string]struct{} // keys published since the last Updates
	signal         chan struct{}
	now            func() time.Time
}

// New starts a catalog whose work ends when ctx is done or Close is called.
// Pass cacheDir == "" for memory-only mode; if cacheDir cannot be opened, New
// logs a warning and falls back to memory-only automatically.
func New(ctx context.Context, backend Backend, cacheDir string) *Catalog {
	var disk diskStore
	if cacheDir != "" {
		if d, err := openDiskCache(cacheDir); err == nil {
			disk = d
		} else {
			slog.Warn("cache unavailable, continuing memory-only", "error", err)
		}
	}
	return newCatalog(ctx, backend, disk)
}

func newCatalog(ctx context.Context, backend Backend, disk diskStore) *Catalog {
	ctx, cancel := context.WithCancel(ctx)
	playlists, _ := backend.(PlaylistBackend)
	summaryBackend, _ := backend.(SummaryBackend)
	return &Catalog{
		backend:        backend,
		playlists:      playlists,
		summaryBackend: summaryBackend,
		disk:           disk,
		ctx:            ctx,
		cancel:         cancel,
		writes:         make(chan struct{}, 1),
		collections:    make(map[string]*trackedCollection),
		changed:        make(map[string]struct{}),
		signal:         make(chan struct{}, 1),
		now:            time.Now,
	}
}

// Policy says how much Load trusts cached data.
type Policy uint8

const (
	// UseCache serves a fresh entry; otherwise it revalidates after publishing
	// any stale entry. It joins an existing fetch for the same collection.
	UseCache Policy = iota
	// Revalidate checks the server even when the entry has not expired.
	Revalidate
	// Refresh supersedes in-flight work and fetches a complete replacement.
	Refresh
)

// maxAge bounds stale watch state and metadata even on servers with no useful
// revision. Reads, count checks, and local patches never extend this age.
const maxAge = 5 * time.Minute

// contentMaxAge bounds how long a library's item list is trusted on a count
// and server version check alone. Opening the library still refreshes it once
// maxAge has passed, so watch state stays current where it is shown.
const contentMaxAge = 24 * time.Hour

// HasPlaylists reports whether the server has playlists.
func (c *Catalog) HasPlaylists() bool { return c.playlists != nil }

// FetchesSummaries reports whether the inspector must ask for synopses on demand.
func (c *Catalog) FetchesSummaries() bool { return c.summaryBackend != nil }

// Summary returns an item's synopsis, empty when it has none.
func (c *Catalog) Summary(ctx context.Context, itemID string) (string, error) {
	if c.summaryBackend == nil {
		return "", ErrNoSummaries
	}
	ctx, finish, err := c.operation(ctx, requestTimeout)
	if err != nil {
		return "", err
	}
	defer finish()
	return c.summaryBackend.Summary(ctx, itemID)
}

// Close cancels outstanding I/O and waits for in-flight catalog work to finish.
func (c *Catalog) Close() {
	c.mu.Lock()
	c.cancel()
	c.mu.Unlock()
	c.wg.Wait()
}

// Cached returns col's cached items without hitting the server, preferring
// in-memory state over disk.
func (c *Catalog) Cached(col Collection) ([]media.ListItem, bool) {
	key := col.Key()
	c.mu.Lock()
	tc := c.collections[key]
	if tc != nil && tc.state.Known {
		items := tc.state.Items
		c.mu.Unlock()
		return items, true
	}
	c.mu.Unlock()
	if c.disk == nil {
		return nil, false
	}
	entry, ok := c.disk.get(key)
	return entry.Items, ok
}

// Load is the single browsing path. Cached data, foreground loads, startup
// sync, and explicit refresh use the same ownership and persistence rules.
// It returns when the collection settles; every intermediate state, including
// cached data shown while the server is asked, is published through Updates.
func (c *Catalog) Load(ctx context.Context, col Collection, policy Policy) (State, error) {
	ctx, finish, err := c.operation(ctx, 0)
	if err != nil {
		return State{}, err
	}
	defer finish()

	key := col.Key()
	var startValidatedRev, startFullValidatedRev uint64
	var started, superseded bool
	for {
		c.mu.Lock()
		if err := c.stopped(ctx); err != nil {
			c.mu.Unlock()
			return State{}, err
		}
		tc := c.track(key)
		if !started {
			startValidatedRev = tc.validatedRev
			startFullValidatedRev = tc.fullValidatedRev
			started = true
		}
		if tc.requested && tc.collection.Version > col.Version {
			col.Version = tc.collection.Version
		}
		tc.collection, tc.requested = col, true
		if !tc.state.Known && c.disk != nil {
			// Cold read from disk outside c.mu; fence against concurrent writes.
			revision := tc.revision
			c.mu.Unlock()
			entry, ok := c.disk.get(key)
			c.mu.Lock()
			if revision != tc.revision {
				c.mu.Unlock()
				continue
			}
			if err := c.stopped(ctx); err != nil {
				c.mu.Unlock()
				return State{}, err
			}
			if tc.collection.Version > col.Version {
				col.Version = tc.collection.Version
			}
			if ok && !tc.state.Known {
				if tc.state.Stale {
					entry.FetchedAt = time.Time{}
				}
				c.accept(col, entry, State{
					Collection: col,
					Items:      entry.Items,
					Revision:   tc.revision,
					Known:      true,
					Stale:      tc.state.Stale || !c.fresh(col, entry),
				})
			}
		}
		ok := tc.state.Known
		var cached State
		var cachedEntry cachedEntry
		if ok {
			cachedEntry = tc.entry
			cached = tc.state
			if cached.Stale || !c.fresh(col, cachedEntry) {
				cached.Stale = true
				cached.Validated = false
				tc.state.Stale = true
				tc.state.Validated = false
			}
		}
		satisfied := ok && !cached.Stale && (policy == UseCache ||
			(policy == Revalidate && tc.validatedRev > startValidatedRev) ||
			(policy == Refresh && tc.fullValidatedRev > startFullValidatedRev))
		if !satisfied {
			wantFull := policy == Refresh || (policy == UseCache && (!ok || cached.Stale))
			if old := tc.flight; old != nil && ((!superseded && policy == Refresh) || old.collection.Version != col.Version || (old.countCheck && wantFull)) {
				tc.cancelFlight()
			}
		}
		current := tc.flight
		if current == nil && satisfied {
			c.mu.Unlock()
			return cached, nil
		}
		if current == nil {
			workCtx, cancel := context.WithTimeout(c.ctx, col.timeout())
			countCheck := policy == Revalidate && ok && c.countCheckable(col, cachedEntry)
			current = &flight{collection: col, countCheck: countCheck, ctx: workCtx, cancel: cancel, done: make(chan struct{})}
			tc.flight = current
			c.startAttempt(tc)
			c.wg.Add(1)
			go c.run(tc, col, current, cachedEntry, countCheck)
		}
		current.subscribers++
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			c.release(tc, current)
			return State{}, ctx.Err()
		case <-current.done:
			c.release(tc, current)
			if ctx.Err() != nil {
				return State{}, ctx.Err()
			}
			if errors.Is(current.err, context.Canceled) && c.ctx.Err() == nil {
				// Another refresh or write superseded this work. Join its replacement
				// without ping-ponging, or start a fresh fetch if validation is still needed.
				superseded = true
				continue
			}
			return current.result, current.err
		}
	}
}

// flight is one server fetch, shared by every Load waiting on it.
type flight struct {
	collection  Collection
	countCheck  bool
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	subscribers int
	result      State
	err         error
}

// trackedCollection is everything the catalog tracks about one collection key.
// Entries are never removed, so a pointer stays valid; fields are guarded by
// c.mu.
type trackedCollection struct {
	key              string
	collection       Collection  // as last requested, with the newest known version
	requested        bool        // Load has asked for it in this session
	flight           *flight     // the in-flight server fetch, if any
	revision         uint64      // advanced by every fetch commit and write fence
	validatedRev     uint64      // revision of the most recent validated fetch (including count checks)
	fullValidatedRev uint64      // revision of the most recent full server fetch
	entry            cachedEntry // cached payload + fetch time + server version
	state            State       // last published
	published        bool
}

// track returns key's collection, creating it on first use. Callers hold c.mu.
func (c *Catalog) track(key string) *trackedCollection {
	tc := c.collections[key]
	if tc == nil {
		tc = &trackedCollection{key: key}
		c.collections[key] = tc
	}
	return tc
}

// cancelFlight stops the in-flight fetch, if any, and reports whether there
// was one.
func (tc *trackedCollection) cancelFlight() bool {
	if tc.flight == nil {
		return false
	}
	tc.flight.cancel()
	tc.flight = nil
	return true
}

// fence cancels the in-flight fetch and advances the revision, so a response
// fetched before a write cannot undo it. It returns the new revision.
func (tc *trackedCollection) fence() uint64 {
	tc.cancelFlight()
	tc.revision++
	return tc.revision
}

func (c *Catalog) fresh(col Collection, entry cachedEntry) bool {
	return c.younger(col, entry, maxAge)
}

// countCheckable reports whether revalidation may confirm a library's cached
// item list by its count instead of downloading it again.
func (c *Catalog) countCheckable(col Collection, entry cachedEntry) bool {
	switch col.Kind {
	case KindMovies, KindShows, KindMixed:
		return c.younger(col, entry, contentMaxAge)
	}
	return false
}

func (c *Catalog) younger(col Collection, entry cachedEntry, limit time.Duration) bool {
	age := c.now().Sub(entry.FetchedAt)
	return !entry.FetchedAt.IsZero() && age >= 0 && age < limit && (col.Version == 0 || entry.Version == col.Version)
}

// stopped reports why work under ctx must end: the catalog closed or the
// caller gave up. The catalog context is checked first because ctx learns of
// Close asynchronously.
func (c *Catalog) stopped(ctx context.Context) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	return ctx.Err()
}

// release drops one subscriber. The last one leaving cancels the fetch.
func (c *Catalog) release(tc *trackedCollection, f *flight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f.subscribers--
	if f.subscribers == 0 && tc.flight == f {
		tc.cancelFlight()
		c.refreshState(tc, nil)
	}
}

// run performs flight f for collection tc and commits its result.
func (c *Catalog) run(tc *trackedCollection, col Collection, f *flight, cached cachedEntry, canCheckCount bool) {
	defer c.wg.Done()
	defer f.cancel()
	progress := func(loaded, total int) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if tc.flight == f {
			c.refreshState(tc, func(st *State) { st.Progress = Progress{loaded, total} })
		}
	}
	// Counts are only an optimization while a complete entry is young.
	// A successful count check must not advance its fetched-at timestamp.
	var entry cachedEntry
	result := State{Collection: col}
	var err error
	countMatched := false
	if canCheckCount {
		var count int
		count, err = c.backend.LibraryItemCount(f.ctx, col.LibraryID, libraryType(col.Kind))
		if err == nil && count == len(cached.Items) {
			entry = cached
			result.Items = cached.Items
			countMatched = true
		}
	}
	if err == nil && !countMatched {
		entry.Items, err = c.fetch(f.ctx, col, progress)
		entry.FetchedAt = c.now()
		entry.Version = col.Version
		result.Items = entry.Items
	}
	// Writes are ordered by the commit lock, so the disk write happens without
	// holding c.mu and cache hits for other collections never wait on it.
	c.commit.Lock()
	defer c.commit.Unlock()
	c.mu.Lock()
	owned := tc.flight == f && f.ctx.Err() == nil
	c.mu.Unlock()
	var saveErr error
	if owned && err == nil && !countMatched && c.disk != nil {
		saveErr = c.disk.put(col.Key(), entry)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if tc.flight != f {
		err = context.Canceled
	} else if f.ctx.Err() != nil {
		err = f.ctx.Err()
	} else if err == nil {
		result.Known = true
		result.Validated = true
		tc.revision++
		tc.validatedRev = tc.revision
		if !countMatched {
			tc.fullValidatedRev = tc.revision
		}
		result.Revision = tc.revision
		if saveErr != nil {
			result.Warning = fmt.Errorf("cache write failed: %w", saveErr)
		}
	}
	if tc.flight == f {
		tc.flight = nil
		if err == nil {
			c.accept(col, entry, result)
			f.result = tc.state
			f.result.Warning = result.Warning
		} else {
			c.refreshState(tc, func(st *State) {
				if !errors.Is(err, context.Canceled) {
					st.Err = err
					if st.Known {
						st.Stale = true
					}
				}
			})
			if !errors.Is(err, context.Canceled) && !errors.Is(err, media.ErrItemNotFound) {
				f.result = tc.state
			} else {
				f.result = State{Collection: col, Attempt: tc.state.Attempt, Err: tc.state.Err}
			}
		}
	}
	f.err = err
	close(f.done)
}

func libraryType(kind Kind) media.LibraryType {
	switch kind {
	case KindMovies:
		return media.LibraryMovie
	case KindShows:
		return media.LibraryShow
	default:
		return media.LibraryMixed
	}
}

// operation makes every public operation part of the catalog lifetime, including
// cache reconciliation after a canceled remote write. Close waits for all of it.
func (c *Catalog) operation(parent context.Context, timeout time.Duration) (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ctx.Err(); err != nil {
		return nil, nil, err
	}
	if err := parent.Err(); err != nil {
		return nil, nil, err
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, timeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	stop := context.AfterFunc(c.ctx, cancel)
	c.wg.Add(1)
	return ctx, func() { stop(); cancel(); c.wg.Done() }, nil
}

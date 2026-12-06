// Package catalog owns collection state, freshness, shared server fetches,
// pagination, and remote mutations reconciled with the local cache.
package catalog

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/media"
)

// Catalog owns every collection's cached snapshot, server fetch and published
// state, and applies writes to the server and the cache.
type Catalog struct {
	backend        Backend
	playlists      PlaylistBackend // nil when the server has none
	summaryBackend SummaryBackend  // nil when listings carry summaries
	cache          Cache
	ctx            context.Context
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	mu             sync.Mutex // request ownership and revisions; never held across I/O
	commit         sync.Mutex // orders cache writes: fetch commits and mutation reconciliation
	mutations      chan struct{}
	collections    map[string]*trackedCollection
	changed        map[string]struct{} // keys published since the last Updates
	signal         chan struct{}
	now            func() time.Time
}

// New starts a catalog whose work ends when ctx is done or Close is called.
func New(ctx context.Context, backend Backend, cache Cache) *Catalog {
	ctx, cancel := context.WithCancel(ctx)
	playlists, _ := backend.(PlaylistBackend)
	summaryBackend, _ := backend.(SummaryBackend)
	return &Catalog{
		backend: backend, playlists: playlists, summaryBackend: summaryBackend, cache: cache, ctx: ctx, cancel: cancel,
		mutations:   make(chan struct{}, 1),
		collections: make(map[string]*trackedCollection),
		changed:     make(map[string]struct{}),
		signal:      make(chan struct{}, 1),
		now:         time.Now,
	}
}

// Policy says how much Load trusts cached data.
type Policy uint8

const (
	// Browse serves a fresh snapshot; otherwise it revalidates after publishing
	// any stale snapshot. It joins an existing fetch for the same collection.
	Browse Policy = iota
	// Revalidate checks the server even when the snapshot has not expired.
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
func (s *Catalog) HasPlaylists() bool { return s.playlists != nil }

// Close cancels outstanding I/O and waits for in-flight catalog work to finish.
func (s *Catalog) Close() {
	s.mu.Lock()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
}

// Load is the single browsing path. Cached data, foreground loads, startup
// sync, and explicit refresh use the same ownership and persistence rules.
// It returns when the collection settles; every intermediate state, including
// cached data shown while the server is asked, is published through Updates.
func (s *Catalog) Load(ctx context.Context, col Collection, policy Policy) (Snapshot, error) {
	ctx, finish, err := s.operation(ctx, 0)
	if err != nil {
		return Snapshot{}, err
	}
	defer finish()

	key := col.Key()
	for {
		s.mu.Lock()
		if err := s.stopped(ctx); err != nil {
			s.mu.Unlock()
			return Snapshot{}, err
		}
		c := s.track(key)
		if c.requested && c.collection.Version > col.Version {
			col.Version = c.collection.Version
		}
		c.collection, c.requested = col, true
		if !c.state.Known {
			// Cold read from disk outside s.mu; fence against concurrent writes.
			revision := c.revision
			s.mu.Unlock()
			entry, ok := s.cache.Load(key)
			s.mu.Lock()
			if revision != c.revision {
				s.mu.Unlock()
				continue
			}
			if err := s.stopped(ctx); err != nil {
				s.mu.Unlock()
				return Snapshot{}, err
			}
			if ok {
				s.accept(col, Snapshot{Entry: entry, Revision: c.revision, Stale: !s.fresh(col, entry)})
			}
		}
		ok := c.state.Known
		var cached Snapshot
		if ok {
			cached = c.state.Snapshot
			cached.Stale = cached.Stale || !s.fresh(col, cached.Entry)
		}
		if old := c.flight; old != nil && (policy == Refresh || old.collection.Version != col.Version) {
			c.cancelFlight()
		}
		current := c.flight
		if current == nil && policy == Browse && ok && !cached.Stale {
			s.mu.Unlock()
			return cached, nil
		}
		if current == nil {
			workCtx, cancel := context.WithTimeout(s.ctx, col.timeout())
			current = &flight{collection: col, ctx: workCtx, cancel: cancel, done: make(chan struct{})}
			c.flight = current
			s.startAttempt(c)
			s.wg.Add(1)
			go s.run(c, col, current, cached, policy == Revalidate && ok && s.countCheckable(col, cached.Entry))
		}
		current.subscribers++
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			s.release(c, current)
			return Snapshot{}, ctx.Err()
		case <-current.done:
			s.release(c, current)
			if ctx.Err() != nil {
				return Snapshot{}, ctx.Err()
			}
			if errors.Is(current.err, context.Canceled) && s.ctx.Err() == nil {
				// Another refresh or mutation superseded this work. Join its replacement
				// instead of failing a still-interested view or reviving an old request.
				policy = Browse
				continue
			}
			if current.err != nil && ok && !errors.Is(current.err, context.Canceled) && !errors.Is(current.err, media.ErrItemNotFound) {
				cached.Stale = true
				return cached, current.err
			}
			return current.result, current.err
		}
	}
}

// flight is one server fetch, shared by every Load waiting on it.
type flight struct {
	collection  Collection
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	subscribers int
	result      Snapshot
	err         error
}

// trackedCollection is everything the catalog tracks about one collection key.
// Entries are never removed, so a pointer stays valid; fields are guarded by
// s.mu.
type trackedCollection struct {
	key        string
	collection Collection // as last requested, with the newest known version
	requested  bool       // Load has asked for it in this session
	flight     *flight    // the in-flight server fetch, if any
	revision   uint64     // advanced by every fetch commit and write fence
	state      State      // last published
	published  bool
}

// track returns key's collection, creating it on first use. Callers hold s.mu.
func (s *Catalog) track(key string) *trackedCollection {
	c := s.collections[key]
	if c == nil {
		c = &trackedCollection{key: key}
		s.collections[key] = c
	}
	return c
}

// cancelFlight stops the in-flight fetch, if any, and reports whether there
// was one.
func (c *trackedCollection) cancelFlight() bool {
	if c.flight == nil {
		return false
	}
	c.flight.cancel()
	c.flight = nil
	return true
}

// fence cancels the in-flight fetch and advances the revision, so a response
// fetched before a write cannot undo it. It returns the new revision.
func (c *trackedCollection) fence() uint64 {
	c.cancelFlight()
	c.revision++
	return c.revision
}

func (s *Catalog) fresh(col Collection, entry cache.Entry) bool {
	return s.younger(col, entry, maxAge)
}

// countCheckable reports whether revalidation may confirm a library's cached
// item list by its count instead of downloading it again.
func (s *Catalog) countCheckable(col Collection, entry cache.Entry) bool {
	switch col.Kind {
	case Movies, Shows, Mixed:
		return s.younger(col, entry, contentMaxAge)
	}
	return false
}

func (s *Catalog) younger(col Collection, entry cache.Entry, limit time.Duration) bool {
	age := s.now().Sub(entry.FetchedAt)
	return !entry.FetchedAt.IsZero() && age >= 0 && age < limit && (col.Version == 0 || entry.Version == col.Version)
}

// stopped reports why work under ctx must end: the catalog closed or the
// caller gave up. The catalog context is checked first because ctx learns of
// Close asynchronously.
func (s *Catalog) stopped(ctx context.Context) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return ctx.Err()
}

// release drops one subscriber. The last one leaving cancels the fetch.
func (s *Catalog) release(c *trackedCollection, f *flight) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f.subscribers--
	if f.subscribers == 0 && c.flight == f {
		c.cancelFlight()
		s.refreshState(c, nil)
	}
}

// run performs flight f for collection c and commits its result.
func (s *Catalog) run(c *trackedCollection, col Collection, f *flight, cached Snapshot, canCheckCount bool) {
	defer s.wg.Done()
	defer f.cancel()
	progress := func(loaded, total int) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c.flight == f {
			s.refreshState(c, func(st *State) { st.Progress = Progress{loaded, total} })
		}
	}
	// Counts are only an optimization while a complete snapshot is young.
	// A successful count check must not advance its fetched-at timestamp.
	var result Snapshot
	var err error
	entry := cached.Entry
	countMatched := false
	if canCheckCount {
		var count int
		count, err = s.backend.GetLibraryItemCount(f.ctx, col.LibraryID, libraryType(col.Kind))
		if err == nil && count == len(entry.Items) {
			result = Snapshot{Entry: entry}
			countMatched = true
		}
	}
	if err == nil && !countMatched {
		result.Items, err = s.fetch(f.ctx, col, progress)
		result.FetchedAt = s.now()
		result.Version = col.Version
	}
	// Writes are ordered by the commit lock, so the disk write happens without
	// holding s.mu and cache hits for other collections never wait on it.
	s.commit.Lock()
	defer s.commit.Unlock()
	s.mu.Lock()
	owned := c.flight == f && f.ctx.Err() == nil
	s.mu.Unlock()
	var saveErr error
	if owned && err == nil && !countMatched {
		saveErr = s.cache.Save(col.Key(), result.Entry)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if c.flight != f {
		err = context.Canceled
	} else if f.ctx.Err() != nil {
		err = f.ctx.Err()
	} else if err == nil {
		result.Validated = true
		c.revision++
		result.Revision = c.revision
		if saveErr != nil {
			result.Warning = fmt.Errorf("cache write failed: %w", saveErr)
		}
	}
	f.result, f.err = result, err
	if c.flight == f {
		c.flight = nil
		if err == nil {
			s.accept(col, result)
		}
		s.refreshState(c, func(st *State) {
			if err != nil && !errors.Is(err, context.Canceled) {
				st.Err = err
			}
		})
	}
	close(f.done)
}

func libraryType(kind Kind) string {
	switch kind {
	case Movies:
		return "movie"
	case Shows:
		return "show"
	default:
		return "mixed"
	}
}

// operation makes every public operation part of the catalog lifetime, including
// cache reconciliation after a canceled remote write. Close waits for all of it.
func (s *Catalog) operation(parent context.Context, timeout time.Duration) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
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
	stop := context.AfterFunc(s.ctx, cancel)
	s.wg.Add(1)
	return ctx, func() { stop(); cancel(); s.wg.Done() }, nil
}

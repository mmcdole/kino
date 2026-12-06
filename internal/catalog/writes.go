package catalog

import (
	"context"
	"errors"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// WriteResult reports a remote write. Patched collections are published through
// Updates; Revalidate lists collections callers should revalidate against the
// server.
type WriteResult struct {
	Revalidate []Collection
	Warning    error
}

// SetWatched marks item played or unplayed on the server and patches affected
// cached collections (including show and season unwatched counts for episodes).
func (c *Catalog) SetWatched(ctx context.Context, item media.Item, libraryID string, played bool) (WriteResult, error) {
	return c.runWrite(ctx, func(ctx context.Context) (WriteResult, error) {
		var err error
		if played {
			err = c.backend.MarkPlayed(ctx, item.ID)
		} else {
			err = c.backend.MarkUnplayed(ctx, item.ID)
		}
		c.commit.Lock()
		defer c.commit.Unlock()
		return c.reconcileWatch(item, libraryID, played, err)
	})
}

// CreatePlaylist creates a playlist on the server (with optional initial itemID)
// and expires cached playlist collections.
func (c *Catalog) CreatePlaylist(ctx context.Context, title, itemID string) (WriteResult, error) {
	return c.runPlaylistWrite(ctx, "", func(ctx context.Context, p PlaylistBackend) error {
		_, err := p.CreatePlaylist(ctx, title, optionalID(itemID))
		return err
	})
}

// AddToPlaylist adds itemID to playlistID on the server and expires affected
// playlist caches.
func (c *Catalog) AddToPlaylist(ctx context.Context, playlistID, itemID string) (WriteResult, error) {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context, p PlaylistBackend) error {
		return p.AddToPlaylist(ctx, playlistID, optionalID(itemID))
	})
}

// RemoveFromPlaylist removes itemID from playlistID on the server and expires
// affected playlist caches.
func (c *Catalog) RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) (WriteResult, error) {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context, p PlaylistBackend) error {
		return p.RemoveFromPlaylist(ctx, playlistID, itemID)
	})
}

// DeletePlaylist deletes playlistID on the server and expires affected playlist
// caches.
func (c *Catalog) DeletePlaylist(ctx context.Context, playlistID string) (WriteResult, error) {
	return c.runPlaylistWrite(ctx, playlistID, func(ctx context.Context, p PlaylistBackend) error {
		return p.DeletePlaylist(ctx, playlistID)
	})
}

func optionalID(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}

// runWrite serializes remote writes and keeps them inside the catalog lifetime
// so Close waits for reconciliation even if the caller cancels.
func (c *Catalog) runWrite(ctx context.Context, fn func(context.Context) (WriteResult, error)) (WriteResult, error) {
	ctx, finish, err := c.operation(ctx, requestTimeout)
	if err != nil {
		return WriteResult{}, err
	}
	defer finish()
	select {
	case c.writes <- struct{}{}:
	case <-ctx.Done():
		return WriteResult{}, ctx.Err()
	}
	defer func() { <-c.writes }()
	if err := ctx.Err(); err != nil {
		return WriteResult{}, err
	}
	return fn(ctx)
}

func (c *Catalog) runPlaylistWrite(ctx context.Context, playlistID string, fn func(context.Context, PlaylistBackend) error) (WriteResult, error) {
	return c.runWrite(ctx, func(ctx context.Context) (WriteResult, error) {
		if c.playlists == nil {
			return WriteResult{}, ErrNoPlaylists
		}
		err := fn(ctx, c.playlists)
		c.commit.Lock()
		defer c.commit.Unlock()
		return c.reconcilePlaylists(playlistID, err)
	})
}

// expire zeroes tc's fetch timestamp and marks it stale so neither UseCache nor
// a 24h count-check can trust it without fetching fresh data. Callers hold c.mu.
func (c *Catalog) expire(tc *trackedCollection) {
	tc.entry.FetchedAt = time.Time{}
	tc.state.Stale = true
	tc.state.Validated = false
	c.refreshState(tc, nil)
}

// watchScope returns the collections an item's watch state can appear in:
// its library's collections and every playlist. Callers hold c.mu.
func (c *Catalog) watchScope(libraryID string) []*trackedCollection {
	var scope []*trackedCollection
	for _, tc := range c.collections {
		col := tc.collection
		if !tc.requested || col.Kind == KindLibraries || col.Kind == KindPlaylists {
			continue
		}
		if libraryID != "" && col.Kind != KindPlaylistItems && col.LibraryID != libraryID {
			continue
		}
		scope = append(scope, tc)
	}
	return scope
}

// reconcileWatch patches the cached projections that contain item and publishes
// only those. In-flight fetches in scope restart, since they may carry the old
// state. If the remote write failed, everything in scope revalidates; if only
// the write-through disk update failed, in-memory state is still patched and
// the cache error is returned as Warning. Callers hold c.commit; c.mu is only
// taken for bookkeeping around disk I/O.
func (c *Catalog) reconcileWatch(item media.Item, libraryID string, played bool, err error) (WriteResult, error) {
	var res WriteResult
	watch := media.WatchChange{ItemID: item.ID, ShowID: item.ShowID, SeasonID: item.ParentID, Played: played}

	c.mu.Lock()
	scope := c.watchScope(libraryID)
	if err != nil {
		for _, tc := range scope {
			tc.cancelFlight()
		}
		c.mu.Unlock()

		expireDisk := func(lists map[string]cachedEntry) map[string]cachedEntry {
			expired := make(map[string]cachedEntry)
			for key, e := range lists {
				if !e.FetchedAt.IsZero() {
					e.FetchedAt = time.Time{}
					expired[key] = e
				}
			}
			return expired
		}
		reconcileErr := func(saved []string, warn error) {
			res.Warning = warn
			c.mu.Lock()
			defer c.mu.Unlock()
			fenced := make(map[*trackedCollection]bool)
			for _, tc := range c.watchScope(libraryID) {
				tc.fence()
				c.expire(tc)
				fenced[tc] = true
				res.Revalidate = append(res.Revalidate, tc.collection)
			}
			for _, key := range saved {
				if tc := c.collections[key]; tc != nil && !fenced[tc] {
					tc.fence()
					c.expire(tc)
				}
			}
		}
		if c.disk != nil {
			c.disk.updateMatching(watch.IDs(), expireDisk, reconcileErr)
		} else {
			reconcileErr(nil, nil)
		}
		return res, err
	}
	var interrupted []*trackedCollection
	for _, tc := range scope {
		if tc.cancelFlight() {
			interrupted = append(interrupted, tc)
		}
	}
	c.mu.Unlock()

	reconcileMem := func(saved []string, warn error) {
		res.Warning = warn
		c.mu.Lock()
		defer c.mu.Unlock()
		// Recompute scope while the disk lock is held (when persistent) so no
		// concurrent Load can observe post-patch disk files before memory updates.
		scope = c.watchScope(libraryID)
		inMem := make(map[string]cachedEntry, len(scope))
		for _, tc := range scope {
			if tc.state.Known {
				inMem[tc.key] = tc.entry
			}
		}
		patched := patchEntries(inMem, watch.Apply)

		fenced := make(map[*trackedCollection]bool)
		for key, entry := range patched {
			tc := c.collections[key]
			revision := tc.fence()
			fenced[tc] = true
			c.accept(tc.collection, entry, State{
				Collection: tc.collection,
				Items:      entry.Items,
				Revision:   revision,
				Known:      true,
				Stale:      tc.state.Stale || !c.fresh(tc.collection, entry),
			})
		}
		// Any tracked collection modified on disk but not patched in memory
		// either has a cold read in flight (fence it to re-read) or is a parent
		// collection whose child existed only on disk (expire and revalidate it
		// without resurrecting potentially older disk items).
		for _, key := range saved {
			if tc := c.collections[key]; tc != nil && tc.requested && !fenced[tc] {
				canceled := tc.cancelFlight()
				tc.fence()
				if tc.state.Known {
					fenced[tc] = true
					c.expire(tc)
					res.Revalidate = append(res.Revalidate, tc.collection)
				} else if canceled {
					fenced[tc] = true
					c.refreshState(tc, nil)
					res.Revalidate = append(res.Revalidate, tc.collection)
				}
			}
		}
		for _, tc := range interrupted {
			if !fenced[tc] {
				tc.fence()
				c.expire(tc)
				res.Revalidate = append(res.Revalidate, tc.collection)
			}
		}
	}
	if c.disk != nil {
		c.disk.updateMatching(watch.IDs(), func(lists map[string]cachedEntry) map[string]cachedEntry {
			return patchEntries(lists, watch.Apply)
		}, reconcileMem)
	} else {
		reconcileMem(nil, nil)
	}
	return res, nil
}

// reconcilePlaylists expires the affected playlist entries. Usable data is
// kept for offline browsing, but a known or uncertain remote change forces
// revalidation. A local change never renews an entry's age.
func (c *Catalog) reconcilePlaylists(playlistID string, err error) (WriteResult, error) {
	res := WriteResult{Revalidate: []Collection{Playlists()}}
	if playlistID != "" {
		res.Revalidate = append(res.Revalidate, PlaylistItems(playlistID))
	}

	// Cancel in-flight fetches before expiring disk, then fence after disk is
	// updated so a concurrent cold Load cannot accept the pre-expiration file.
	c.mu.Lock()
	for _, col := range res.Revalidate {
		c.track(col.Key()).cancelFlight()
	}
	c.mu.Unlock()

	if c.disk != nil {
		for _, col := range res.Revalidate {
			if entry, ok := c.disk.get(col.Key()); ok {
				entry.FetchedAt = time.Time{}
				if saveErr := c.disk.put(col.Key(), entry); saveErr != nil {
					res.Warning = errors.Join(res.Warning, saveErr)
				}
			}
		}
	}

	c.mu.Lock()
	for _, col := range res.Revalidate {
		tc := c.track(col.Key())
		tc.fence()
		c.expire(tc)
	}
	c.mu.Unlock()
	return res, err
}

// patchEntries adapts a media rule over item lists to cached entries, keeping
// each entry's fetch time and server version.
func patchEntries(lists map[string]cachedEntry, apply func(map[string][]media.ListItem) map[string][]media.ListItem) map[string]cachedEntry {
	items := make(map[string][]media.ListItem, len(lists))
	for key, l := range lists {
		items[key] = l.Items
	}
	changed := make(map[string]cachedEntry)
	for key, patched := range apply(items) {
		l := lists[key]
		l.Items = patched
		changed[key] = l
	}
	return changed
}

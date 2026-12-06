package catalog

import (
	"context"
	"errors"
	"time"

	"github.com/mmcdole/kino/internal/cache"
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

// expire republishes tc as needing revalidation. Callers hold c.mu.
func (c *Catalog) expire(tc *trackedCollection) {
	c.refreshState(tc, func(st *State) { st.Stale = true })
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
// taken for bookkeeping around the cache I/O.
func (c *Catalog) reconcileWatch(item media.Item, libraryID string, played bool, err error) (WriteResult, error) {
	c.mu.Lock()
	scope := c.watchScope(libraryID)
	var interrupted []*trackedCollection
	for _, tc := range scope {
		if tc.cancelFlight() {
			interrupted = append(interrupted, tc)
		}
	}
	c.mu.Unlock()

	var res WriteResult
	if err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, tc := range scope {
			tc.fence()
			c.expire(tc)
			res.Revalidate = append(res.Revalidate, tc.collection)
		}
		return res, err
	}

	watch := media.WatchChange{ItemID: item.ID, ShowID: item.ShowID, SeasonID: item.ParentID, Played: played}
	saved, warn := c.cache.Update(watch.IDs(), func(lists map[string]cache.Entry) map[string]cache.Entry {
		return patchLists(lists, watch.Apply)
	})
	res.Warning = warn

	c.mu.Lock()
	defer c.mu.Unlock()
	inMem := make(map[string]cache.Entry, len(scope))
	for _, tc := range scope {
		if tc.state.Known {
			inMem[tc.key] = tc.entry
		}
	}
	patched := patchLists(inMem, watch.Apply)

	fenced := make(map[*trackedCollection]bool)
	for key, entry := range patched {
		tc := c.collections[key]
		revision := tc.fence()
		fenced[tc] = true
		c.accept(tc.collection, entry, Result{Items: entry.Items, Revision: revision, Stale: !c.fresh(tc.collection, entry)})
	}
	// Fence any requested-but-not-yet-warmed collection whose disk entry was
	// updated so an in-flight cold cache read retries against the patched file.
	for _, key := range saved {
		if tc := c.collections[key]; tc != nil && tc.requested && !fenced[tc] {
			tc.fence()
			fenced[tc] = true
		}
	}
	for _, tc := range interrupted {
		if !fenced[tc] {
			tc.fence()
			c.expire(tc)
			res.Revalidate = append(res.Revalidate, tc.collection)
		}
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
	c.mu.Lock()
	for _, col := range res.Revalidate {
		tc := c.track(col.Key())
		tc.fence()
		c.expire(tc)
	}
	c.mu.Unlock()

	for _, col := range res.Revalidate {
		if entry, ok := c.cache.Get(col.Key()); ok {
			entry.FetchedAt = time.Time{}
			if saveErr := c.cache.Put(col.Key(), entry); saveErr != nil {
				res.Warning = errors.Join(res.Warning, saveErr)
			}
		}
	}
	return res, err
}

// patchLists adapts a media rule over item lists to cached entries, keeping
// each entry's fetch time and server version.
func patchLists(lists map[string]cache.Entry, apply func(map[string][]media.ListItem) map[string][]media.ListItem) map[string]cache.Entry {
	items := make(map[string][]media.ListItem, len(lists))
	for key, l := range lists {
		items[key] = l.Items
	}
	changed := make(map[string]cache.Entry)
	for key, patched := range apply(items) {
		l := lists[key]
		l.Items = patched
		changed[key] = l
	}
	return changed
}

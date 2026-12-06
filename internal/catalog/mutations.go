package catalog

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/media"
)

// MutationKind is the kind of write a Mutation makes.
type MutationKind uint8

const (
	MutationWatch MutationKind = iota
	MutationCreatePlaylist
	MutationAddToPlaylist
	MutationRemoveFromPlaylist
	MutationDeletePlaylist
)

// Mutation is one write to the server. Each kind uses only the fields it
// needs; Title is also echoed back for the caller's messages.
type Mutation struct {
	Kind       MutationKind
	ItemID     string
	ShowID     string // parents of an episode, for watch count rollup
	SeasonID   string
	PlaylistID string
	LibraryID  string
	Title      string
	Played     bool
}

// itemIDs returns the mutation's item as the list playlist writes take.
func (m Mutation) itemIDs() []string {
	if m.ItemID == "" {
		return nil
	}
	return []string{m.ItemID}
}

// Change reports a write. Reconciled snapshots are published through Updates;
// Collections lists collections that must be revalidated against the server.
type Change struct {
	Mutation    Mutation
	Applied     bool
	Collections []Collection
	Warning     error
}

// Mutate serializes remote writes and reconciles the cache before publishing
// success. The change remains explicit when a server may have partly applied a
// multi-item request: affected views revalidate even when an error is returned.
func (s *Catalog) Mutate(ctx context.Context, m Mutation) (Change, error) {
	ctx, finish, startErr := s.operation(ctx, requestTimeout)
	if startErr != nil {
		return Change{}, startErr
	}
	defer finish()
	select {
	case s.mutations <- struct{}{}:
	case <-ctx.Done():
		return Change{}, ctx.Err()
	}
	defer func() { <-s.mutations }()
	if err := ctx.Err(); err != nil {
		return Change{}, err
	}
	change := Change{Mutation: m}
	if m.Kind != MutationWatch && s.playlists == nil {
		return change, ErrNoPlaylists
	}
	var err error
	switch m.Kind {
	case MutationWatch:
		if m.Played {
			err = s.backend.MarkPlayed(ctx, m.ItemID)
		} else {
			err = s.backend.MarkUnplayed(ctx, m.ItemID)
		}
	case MutationCreatePlaylist:
		_, err = s.playlists.CreatePlaylist(ctx, m.Title, m.itemIDs())
	case MutationAddToPlaylist:
		err = s.playlists.AddToPlaylist(ctx, m.PlaylistID, m.itemIDs())
	case MutationRemoveFromPlaylist:
		err = s.playlists.RemoveFromPlaylist(ctx, m.PlaylistID, m.ItemID)
	case MutationDeletePlaylist:
		err = s.playlists.DeletePlaylist(ctx, m.PlaylistID)
	default:
		return change, fmt.Errorf("unknown mutation %d", m.Kind)
	}
	change.Applied = err == nil
	s.commit.Lock()
	defer s.commit.Unlock()
	if m.Kind == MutationWatch {
		return s.reconcileWatch(m, change, err)
	}
	return s.reconcilePlaylists(m, change, err)
}

// expire republishes c as needing revalidation. Callers hold s.mu.
func (s *Catalog) expire(c *trackedCollection) {
	s.refreshState(c, func(st *State) { st.Snapshot.Stale = true })
}

// watchScope returns the collections an item's watch state can appear in:
// its library's collections and every playlist. Callers hold s.mu.
func (s *Catalog) watchScope(m Mutation) []*trackedCollection {
	var scope []*trackedCollection
	for _, c := range s.collections {
		col := c.collection
		if !c.requested || col.Kind == Libraries || col.Kind == Playlists {
			continue
		}
		if m.LibraryID != "" && col.Kind != PlaylistItems && col.LibraryID != m.LibraryID {
			continue
		}
		scope = append(scope, c)
	}
	return scope
}

// reconcileWatch patches the cached projections that contain the item and
// publishes only those. In-flight fetches in scope restart, since they may
// carry the old state. If the remote write failed, everything in scope
// revalidates; if only the write-through disk update failed, in-memory
// snapshots are still patched and the cache error is returned as Warning.
// Callers hold s.commit; s.mu is only taken for bookkeeping around the cache I/O.
func (s *Catalog) reconcileWatch(m Mutation, change Change, err error) (Change, error) {
	s.mu.Lock()
	scope := s.watchScope(m)
	var interrupted []*trackedCollection
	for _, c := range scope {
		if c.cancelFlight() {
			interrupted = append(interrupted, c)
		}
	}
	s.mu.Unlock()

	if err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, c := range scope {
			c.fence()
			s.expire(c)
			change.Collections = append(change.Collections, c.collection)
		}
		return change, err
	}

	watch := media.WatchChange{ItemID: m.ItemID, ShowID: m.ShowID, SeasonID: m.SeasonID, Played: m.Played}
	saved, warn := s.cache.Update(watch.IDs(), func(lists map[string]cache.Entry) map[string]cache.Entry {
		return patchLists(lists, watch.Apply)
	})
	change.Warning = warn

	s.mu.Lock()
	defer s.mu.Unlock()
	inMem := make(map[string]cache.Entry, len(scope))
	for _, c := range scope {
		if c.state.Known {
			inMem[c.key] = c.state.Snapshot.Entry
		}
	}
	patched := patchLists(inMem, watch.Apply)

	fenced := make(map[*trackedCollection]bool)
	for key, entry := range patched {
		c := s.collections[key]
		revision := c.fence()
		fenced[c] = true
		s.accept(c.collection, Snapshot{Entry: entry, Revision: revision, Stale: !s.fresh(c.collection, entry)})
	}
	// Fence any requested-but-not-yet-warmed collection whose disk snapshot was
	// updated so an in-flight cold cache read retries against the patched file.
	for _, key := range saved {
		if c := s.collections[key]; c != nil && c.requested && !fenced[c] {
			c.fence()
			fenced[c] = true
		}
	}
	for _, c := range interrupted {
		if !fenced[c] {
			c.fence()
			s.expire(c)
			change.Collections = append(change.Collections, c.collection)
		}
	}
	return change, nil
}

// reconcilePlaylists expires the affected playlist snapshots. Usable data is
// kept for offline browsing, but a known or uncertain remote change forces
// revalidation. A local change never renews a snapshot's age.
func (s *Catalog) reconcilePlaylists(m Mutation, change Change, err error) (Change, error) {
	change.Collections = []Collection{{Kind: Playlists}}
	if m.PlaylistID != "" {
		change.Collections = append(change.Collections, Collection{Kind: PlaylistItems, ID: m.PlaylistID})
	}
	s.mu.Lock()
	for _, col := range change.Collections {
		c := s.track(col.Key())
		c.fence()
		s.expire(c)
	}
	s.mu.Unlock()

	for _, col := range change.Collections {
		if entry, ok := s.cache.Load(col.Key()); ok {
			entry.FetchedAt = time.Time{}
			if saveErr := s.cache.Save(col.Key(), entry); saveErr != nil {
				change.Warning = errors.Join(change.Warning, saveErr)
			}
		}
	}
	return change, err
}

// patchLists adapts a media rule over item lists to cached snapshots,
// keeping each snapshot's fetch time and server version.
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

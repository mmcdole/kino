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
// Resources lists collections that must be revalidated against the server.
type Change struct {
	Mutation  Mutation
	Applied   bool
	Resources []Resource
	Warning   error
}

// Mutate serializes remote writes and reconciles the cache before publishing
// success. The change remains explicit when a server may have partly applied a
// multi-item request: affected views revalidate even when an error is returned.
func (s *Service) Mutate(ctx context.Context, m Mutation) (Change, error) {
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
func (s *Service) expire(c *collection) {
	s.refreshState(c, func(st *State) { st.Snapshot.Stale = true })
}

// watchScope returns the collections an item's watch state can appear in:
// its library's collections and every playlist. Callers hold s.mu.
func (s *Service) watchScope(m Mutation) []*collection {
	var scope []*collection
	for _, c := range s.collections {
		r := c.resource
		if !c.requested || r.Kind == Libraries || r.Kind == Playlists {
			continue
		}
		if m.LibraryID != "" && r.Kind != PlaylistItems && r.LibraryID != m.LibraryID {
			continue
		}
		scope = append(scope, c)
	}
	return scope
}

// reconcileWatch patches the cached projections that contain the item and
// publishes only those. In-flight fetches in scope restart, since they may
// carry the old state. If the write failed or the cache could not be
// patched, everything in scope revalidates. Callers hold s.commit; s.mu is
// only taken for bookkeeping around the cache I/O.
func (s *Service) reconcileWatch(m Mutation, change Change, err error) (Change, error) {
	s.mu.Lock()
	scope := s.watchScope(m)
	var interrupted []*collection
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
			change.Resources = append(change.Resources, c.resource)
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

	fenced := make(map[*collection]bool)
	for key, entry := range patched {
		c := s.collections[key]
		revision := c.fence()
		fenced[c] = true
		s.accept(Snapshot{Resource: c.resource, Entry: entry, Revision: revision, Stale: !s.fresh(c.resource, entry)})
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
			change.Resources = append(change.Resources, c.resource)
		}
	}
	return change, nil
}

// reconcilePlaylists expires the affected playlist snapshots. Usable data is
// kept for offline browsing, but a known or uncertain remote change forces
// revalidation. A local change never renews a snapshot's age.
func (s *Service) reconcilePlaylists(m Mutation, change Change, err error) (Change, error) {
	change.Resources = []Resource{{Kind: Playlists}}
	if m.PlaylistID != "" {
		change.Resources = append(change.Resources, Resource{Kind: PlaylistItems, ID: m.PlaylistID})
	}
	s.mu.Lock()
	for _, r := range change.Resources {
		c := s.track(r.Key())
		c.fence()
		s.expire(c)
	}
	s.mu.Unlock()

	for _, r := range change.Resources {
		if entry, ok := s.cache.Load(r.Key()); ok {
			entry.FetchedAt = time.Time{}
			if saveErr := s.cache.Save(r.Key(), entry); saveErr != nil {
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

package catalog

import (
	"context"

	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/media"
)

// State is the catalog's current view of one collection. Published item slices
// are never modified afterwards, so consumers may keep them without copying.
type State struct {
	Collection Collection
	Items      []media.ListItem
	Revision   uint64
	Known      bool // Items holds data, from the cache or the server
	Validated  bool // checked against the server (including via count check)
	Stale      bool
	Fetching   bool // a server request for this collection is in flight
	Attempt    uint64
	Progress   Progress
	Err        error // the last attempt's failure; only a validated result clears it
}

// Result is one complete item list returned by Load, with freshness metadata.
type Result struct {
	Items     []media.ListItem
	Revision  uint64
	Validated bool
	Stale     bool
	// Warning means usable data was fetched but could not be persisted.
	Warning error
}

// Progress reports pagination of a large collection.
type Progress struct{ Loaded, Total int }

// Updates blocks until at least one collection has changed since the previous
// call, then returns the latest state of each changed collection. States are
// complete, so a consumer that only keeps the latest never needs the ones in
// between.
func (c *Catalog) Updates(ctx context.Context) ([]State, error) {
	select {
	case <-c.signal:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]State, 0, len(c.changed))
	for key := range c.changed {
		out = append(out, c.collections[key].state)
	}
	clear(c.changed)
	return out, nil
}

// publish records st as tc's state, marks it changed and wakes Updates. It
// never blocks. Callers hold c.mu.
func (c *Catalog) publish(tc *trackedCollection, st State) {
	st.Fetching = tc.flight != nil
	tc.state, tc.published = st, true
	c.changed[tc.key] = struct{}{}
	select {
	case c.signal <- struct{}{}:
	default:
	}
}

// accept records entry and res if newer than the published state. A validated
// result clears the collection's error. Callers hold c.mu.
func (c *Catalog) accept(col Collection, entry cache.Entry, res Result) {
	tc := c.track(col.Key())
	st := tc.state
	if st.Known && (res.Revision < st.Revision ||
		res.Revision == st.Revision && res.Stale == st.Stale && !res.Validated) {
		return
	}
	tc.entry = entry
	st.Collection = col
	st.Items = res.Items
	st.Revision = res.Revision
	st.Known = true
	st.Validated = res.Validated
	st.Stale = res.Stale
	if res.Validated {
		st.Err = nil
	}
	c.publish(tc, st)
}

// startAttempt records a new server request for tc. Callers hold c.mu.
func (c *Catalog) startAttempt(tc *trackedCollection) {
	st := tc.state
	st.Collection = tc.collection
	st.Attempt++
	st.Progress = Progress{}
	c.publish(tc, st)
}

// refreshState republishes tc after its flight or freshness changed.
// Callers hold c.mu.
func (c *Catalog) refreshState(tc *trackedCollection, update func(*State)) {
	st := tc.state
	if !tc.published {
		if !tc.requested {
			return // nothing has asked for this collection
		}
		st.Collection = tc.collection
	}
	if update != nil {
		update(&st)
	}
	c.publish(tc, st)
}

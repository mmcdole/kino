package catalog

import (
	"context"

	"github.com/mmcdole/kino/internal/media"
)

// State is a collection's items, freshness, and fetch status. It is both what
// Load returns and what Updates pushes. Published item slices are never
// modified afterwards, so consumers may keep them without copying.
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
	Warning    error // non-nil on Load when fetched data couldn't be written to disk
}

// Progress reports pagination of a large collection.
type Progress struct{ Loaded, Total int }

// Updates blocks until at least one collection has changed since the previous
// call (or ctx is canceled / Close is called), then returns the latest state of
// each changed collection. States are complete, so a consumer that only keeps
// the latest never needs the ones in between.
func (c *Catalog) Updates(ctx context.Context) ([]State, error) {
	for {
		c.mu.Lock()
		if err := c.stopped(ctx); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		if len(c.changed) > 0 {
			out := make([]State, 0, len(c.changed))
			for key := range c.changed {
				out = append(out, c.collections[key].state)
			}
			clear(c.changed)
			c.mu.Unlock()
			return out, nil
		}
		c.mu.Unlock()
		select {
		case <-c.signal:
		case <-c.ctx.Done():
			return nil, c.ctx.Err()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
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

// accept records entry and incoming state if newer than the published state.
// A validated state clears the collection's error. Callers hold c.mu.
func (c *Catalog) accept(col Collection, entry cachedEntry, next State) {
	tc := c.track(col.Key())
	st := tc.state
	if st.Known && (next.Revision < st.Revision ||
		next.Revision == st.Revision && next.Stale == st.Stale && !next.Validated) {
		return
	}
	tc.entry = entry
	st.Collection = col
	st.Items = next.Items
	st.Revision = next.Revision
	st.Known = true
	st.Validated = next.Validated
	st.Stale = next.Stale
	if next.Validated {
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

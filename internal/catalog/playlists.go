package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/mmcdole/kino/internal/media"
)

// playlistCheckConcurrency bounds how many playlists are checked at once.
const playlistCheckConcurrency = 4

// CheckPlaylists returns every playlist and whether each one contains itemID.
// Every playlist is verified against the server; unknown never means absent.
func (c *Catalog) CheckPlaylists(ctx context.Context, itemID string) (playlists []*media.Playlist, contains map[string]bool, err error) {
	if c.playlists == nil {
		return nil, nil, ErrNoPlaylists
	}
	ctx, finish, startErr := c.operation(ctx, requestTimeout)
	if startErr != nil {
		return nil, nil, startErr
	}
	defer finish()

	res, err := c.Load(ctx, Playlists(), Revalidate)
	if err != nil {
		return nil, nil, err
	}
	for _, item := range res.Items {
		if p, ok := item.(*media.Playlist); ok {
			playlists = append(playlists, p)
		}
	}

	contains = make(map[string]bool, len(playlists))
	var (
		mu       sync.Mutex
		failures []error
		wg       sync.WaitGroup
		slots    = make(chan struct{}, playlistCheckConcurrency)
	)
	for _, playlist := range playlists {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			items, err := c.Load(ctx, PlaylistItems(playlist.ID), Revalidate)
			present := slices.ContainsFunc(items.Items, func(item media.ListItem) bool { return item.GetID() == itemID })
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failures = append(failures, fmt.Errorf("playlist %q: %w", playlist.Title, err))
				return
			}
			contains[playlist.ID] = present
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	if len(failures) > 0 {
		return nil, nil, errors.Join(failures...)
	}
	return playlists, contains, nil
}

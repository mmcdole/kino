package catalog

import (
	"context"

	"github.com/mmcdole/kino/internal/media"
)

// pageSize is how many library items each paginated request asks for.
const pageSize = 50

// fetchLibrary paginates one library until an empty page or the first
// reported total is reached. Items are deduplicated by ID because offset
// pagination under concurrent server-side mutation can repeat items across
// page boundaries.
func (c *Catalog) fetchLibrary(ctx context.Context, lib media.Library) ([]media.ListItem, error) {
	var all []media.ListItem
	seen := make(map[string]bool)
	offset := 0
	knownTotal := 0

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		items, total, err := c.backend.LibraryItems(ctx, lib, offset, pageSize)
		if err != nil {
			return nil, err
		}
		if total > 0 && knownTotal == 0 {
			knownTotal = total
		}

		for _, item := range items {
			id := item.GetID()
			if id != "" && seen[id] {
				continue
			}
			seen[id] = true
			all = append(all, item)
		}

		if len(items) == 0 || (knownTotal > 0 && len(all) >= knownTotal) {
			break
		}
		offset += len(items)
	}

	return all, nil
}

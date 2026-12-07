package catalog

import (
	"context"

	"github.com/mmcdole/kino/internal/media"
)

// pageSize is how many library items each paginated request asks for.
const pageSize = 50

// fetchAll paginates a listing endpoint until an empty page or total is reached.
// Items are deduplicated by ID because offset pagination under concurrent
// server-side mutation can repeat items across page boundaries.
func fetchAll[T media.ListItem](
	ctx context.Context,
	fetch func(ctx context.Context, offset, limit int) ([]T, int, error),
	chunkSize int,
	onProgress func(loaded, total int),
) ([]T, error) {
	var all []T
	seen := make(map[string]bool)
	offset := 0
	knownTotal := 0

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		items, total, err := fetch(ctx, offset, chunkSize)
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

		if onProgress != nil {
			onProgress(len(all), knownTotal)
		}

		if len(items) == 0 || (knownTotal > 0 && len(all) >= knownTotal) {
			break
		}
		offset += len(items)
	}

	return all, nil
}

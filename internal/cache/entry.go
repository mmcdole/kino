package cache

import (
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// Entry is a cached collection snapshot. FetchedAt records a successful fetch,
// never a read or local watch-state edit. Version is the server's revision,
// when available; its meaning is independent of the local clock.
type Entry struct {
	Items     []media.ListItem
	FetchedAt time.Time
	Version   int64
}

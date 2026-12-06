package catalog

import (
	"context"
	"errors"

	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/media"
)

// Backend and Cache describe the operations consumed by Catalog.
// Concrete adapters remain independently testable.
type Backend interface {
	GetLibraries(ctx context.Context) ([]media.Library, error)
	GetMovies(ctx context.Context, libID string, offset, limit int) ([]*media.Item, int, error)
	GetShows(ctx context.Context, libID string, offset, limit int) ([]*media.Show, int, error)
	GetSeasons(ctx context.Context, showID string) ([]*media.Season, error)
	GetEpisodes(ctx context.Context, seasonID string) ([]*media.Item, error)

	// GetLibraryItemCount returns the number of top-level items in a library
	// (movies and/or shows, matching what a full sync would fetch) without
	// downloading them. Used for cheap cache validation: library timestamps
	// don't reliably change when items are added.
	GetLibraryItemCount(ctx context.Context, libID, libType string) (int, error)

	MarkPlayed(ctx context.Context, itemID string) error
	MarkUnplayed(ctx context.Context, itemID string) error
}

// MixedBackend is a Backend whose server supports mixed movie/show libraries.
type MixedBackend interface {
	GetMixedContent(ctx context.Context, libID string, offset, limit int) ([]media.ListItem, int, error)
}

// PlaylistBackend is a Backend whose server has playlists.
type PlaylistBackend interface {
	GetPlaylists(ctx context.Context) ([]*media.Playlist, error)
	GetPlaylistItems(ctx context.Context, playlistID string) ([]*media.Item, error)
	CreatePlaylist(ctx context.Context, title string, itemIDs []string) (*media.Playlist, error)
	AddToPlaylist(ctx context.Context, playlistID string, itemIDs []string) error
	RemoveFromPlaylist(ctx context.Context, playlistID string, itemID string) error
	DeletePlaylist(ctx context.Context, playlistID string) error
}

// SummaryBackend is a Backend whose listings leave out synopses, so the
// inspector asks for one item's at a time.
type SummaryBackend interface {
	GetSummary(ctx context.Context, itemID string) (string, error)
}

var (
	// ErrNoPlaylists is a playlist load or write on a server without playlists.
	ErrNoPlaylists = errors.New("this server has no playlists")
	// ErrNoSummaries is a summary request on a server whose listings already carry them.
	ErrNoSummaries = errors.New("this server lists summaries with items")
)

// Cache supports concurrent reads and stores immutable entries. Update
// passes every entry mentioning one of matchIDs to fn and saves the results.
type Cache interface {
	Get(key string) (cache.Entry, bool)
	Put(key string, entry cache.Entry) error
	Update(matchIDs []string, fn func(map[string]cache.Entry) map[string]cache.Entry) ([]string, error)
}

package catalog

import (
	"context"
	"errors"

	"github.com/mmcdole/kino/internal/media"
)

// Backend describes the server operations consumed by Catalog.
// Concrete adapters remain independently testable.
type Backend interface {
	Libraries(ctx context.Context) ([]media.Library, error)
	Movies(ctx context.Context, libID string, offset, limit int) ([]*media.Item, int, error)
	Shows(ctx context.Context, libID string, offset, limit int) ([]*media.Show, int, error)
	Seasons(ctx context.Context, showID string) ([]*media.Season, error)
	Episodes(ctx context.Context, seasonID string) ([]*media.Item, error)

	// LibraryItemCount returns the number of top-level items in a library
	// (movies and/or shows, matching what a full sync would fetch) without
	// downloading them. Used for cheap cache validation: library timestamps
	// don't reliably change when items are added.
	LibraryItemCount(ctx context.Context, libID string, libType media.LibraryType) (int, error)

	MarkPlayed(ctx context.Context, itemID string) error
	MarkUnplayed(ctx context.Context, itemID string) error
}

// MixedBackend is a Backend whose server supports mixed movie/show libraries.
type MixedBackend interface {
	MixedContent(ctx context.Context, libID string, offset, limit int) ([]media.ListItem, int, error)
}

// PlaylistBackend is a Backend whose server has playlists.
type PlaylistBackend interface {
	Playlists(ctx context.Context) ([]*media.Playlist, error)
	PlaylistItems(ctx context.Context, playlistID string) ([]*media.Item, error)
	CreatePlaylist(ctx context.Context, title string, itemIDs []string) (*media.Playlist, error)
	AddToPlaylist(ctx context.Context, playlistID string, itemIDs []string) error
	RemoveFromPlaylist(ctx context.Context, playlistID string, itemID string) error
	DeletePlaylist(ctx context.Context, playlistID string) error
}

// SummaryBackend is a Backend whose listings leave out synopses, so the
// inspector asks for one item's at a time.
type SummaryBackend interface {
	Summary(ctx context.Context, itemID string) (string, error)
}

var (
	// ErrNoPlaylists is a playlist load or write on a server without playlists.
	ErrNoPlaylists = errors.New("this server has no playlists")
	// ErrNoSummaries is a summary request on a server whose listings already carry them.
	ErrNoSummaries = errors.New("this server lists summaries with items")
)

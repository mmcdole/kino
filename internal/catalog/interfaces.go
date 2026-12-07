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
	LibraryItems(ctx context.Context, libID string, libType media.LibraryType, offset, limit int) ([]media.ListItem, int, error)
	Seasons(ctx context.Context, showID string) ([]*media.Season, error)
	Episodes(ctx context.Context, seasonID string) ([]*media.Item, error)
	SetWatched(ctx context.Context, itemID string, played bool) error
}

// PlaylistBackend is a Backend whose server has playlists or lists.
type PlaylistBackend interface {
	Playlists(ctx context.Context) ([]*media.Playlist, error)
	PlaylistItems(ctx context.Context, playlistID string) ([]media.ListItem, error)
	CreatePlaylist(ctx context.Context, title, itemID string) error
	AddToPlaylist(ctx context.Context, playlistID, itemID string) error
	RemoveFromPlaylist(ctx context.Context, playlistID, itemID string) error
	DeletePlaylist(ctx context.Context, playlistID string) error
}

// ShowPlaylistBackend is an optional interface implemented by backends whose
// playlists can hold TV shows as first-class entries (Kivo), rather than only
// movies and episodes (Plex, Jellyfin).
type ShowPlaylistBackend interface {
	SupportsShowPlaylists() bool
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

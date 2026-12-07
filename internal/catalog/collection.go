package catalog

import (
	"fmt"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// Kind identifies which kind of list a Collection addresses.
type Kind uint8

const (
	KindLibraries Kind = iota
	KindMovies
	KindShows
	KindMixed
	KindSeasons
	KindEpisodes
	KindPlaylists
	KindPlaylistItems
)

// Collection addresses one browsable list and its ancestry. Version is an
// optional server revision, not part of the collection's identity.
type Collection struct {
	Kind      Kind
	ID        string
	LibraryID string
	ShowID    string
	Version   int64
}

// Libraries addresses the server's top-level library list.
func Libraries() Collection { return Collection{Kind: KindLibraries} }

// Library addresses a library's contents, picking the kind from its type.
func Library(lib media.Library) Collection {
	kind := KindMixed
	switch lib.Type {
	case media.LibraryMovie:
		kind = KindMovies
	case media.LibraryShow:
		kind = KindShows
	}
	return Collection{Kind: kind, ID: lib.ID, LibraryID: lib.ID, Version: lib.UpdatedAt}
}

// Seasons addresses the seasons of one show.
func Seasons(libraryID, showID string) Collection {
	return Collection{Kind: KindSeasons, ID: showID, LibraryID: libraryID, ShowID: showID}
}

// Episodes addresses the episodes of one season.
func Episodes(libraryID, showID, seasonID string) Collection {
	return Collection{Kind: KindEpisodes, ID: seasonID, LibraryID: libraryID, ShowID: showID}
}

// Playlists addresses the user's playlists.
func Playlists() Collection { return Collection{Kind: KindPlaylists} }

// PlaylistItems addresses the playable items inside one playlist.
func PlaylistItems(playlistID string) Collection {
	return Collection{Kind: KindPlaylistItems, ID: playlistID}
}

// Key identifies c's collection in the cache and in published states. It
// leaves out Version, which is not part of the identity.
func (c Collection) Key() string {
	return fmt.Sprintf("%d/%q/%q/%q", c.Kind, c.LibraryID, c.ShowID, c.ID)
}

// Operation deadlines. Library contents paginate, so they get longer.
const (
	requestTimeout = 30 * time.Second
	contentTimeout = 10 * time.Minute
)

// timeout bounds one server fetch of c.
func (c Collection) timeout() time.Duration {
	switch c.Kind {
	case KindMovies, KindShows, KindMixed:
		return contentTimeout
	default:
		return requestTimeout
	}
}

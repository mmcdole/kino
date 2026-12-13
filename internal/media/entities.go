// Package media defines library items, watch status, and playback data shared by Kino's clients and views.
package media

import "time"

// ListItem identifies a media entity that can appear in a list (Library, Show,
// Season, Item, or Playlist).
type ListItem interface {
	GetID() string
	GetTitle() string
}

// Type distinguishes content types
type Type int

const (
	TypeMovie Type = iota
	TypeShow
	TypeEpisode
)

// Item represents a playable item (Movie or Episode)
type Item struct {
	ID         string        // Server-specific unique identifier
	Title      string        // Display title
	SortTitle  string        // Title used for sorting
	LibraryID  string        // Parent library ID
	Summary    string        // Plot synopsis
	Year       int           // Release year
	AddedAt    int64         // Unix timestamp when added to library
	UpdatedAt  int64         // Unix timestamp when last updated
	Duration   time.Duration // Total runtime
	ViewOffset time.Duration // Watch progress
	IsPlayed   bool          // Whether item is marked as watched
	Type       Type          // Movie or Episode

	// Episode-specific fields (empty for movies)
	ShowTitle  string // Parent show name
	ShowID     string // Parent show ID (for navigation)
	SeasonNum  int    // Season number (0 = specials)
	EpisodeNum int    // Episode number within season
	ParentID   string // Season ID (for navigation)

	// Rating (0-10 scale, audience/community rating)
	Rating float64

	// Content rating (e.g., "PG-13", "R", "TV-MA")
	ContentRating string

	// Technical metadata
	FileSize      int64  // File size in bytes
	Bitrate       int    // Bitrate in kbps
	Width         int    // Video width in pixels
	Height        int    // Video height in pixels
	VideoCodec    string // Normalized: "HEVC", "H.264", "AV1"
	AudioCodec    string // Normalized: "AAC", "AC3", "DTS"
	AudioChannels int    // Channel count: 2, 6, 8
	Container     string // "mkv", "mp4"
}

// WatchStatus returns the watch status of the media item
func (m Item) WatchStatus() WatchStatus {
	if m.IsPlayed {
		return WatchStatusWatched
	}
	if m.ViewOffset > 0 {
		return WatchStatusInProgress
	}
	return WatchStatusUnwatched
}

// ResumePosition starts completed items over and resumes items in progress.
func (m Item) ResumePosition() time.Duration {
	if m.WatchStatus() == WatchStatusInProgress {
		return m.ViewOffset
	}
	return 0
}

// ListItem interface implementation for Item

func (m *Item) GetID() string    { return m.ID }
func (m *Item) GetTitle() string { return m.Title }

// Show represents a TV series container
type Show struct {
	ID             string // Server-specific unique identifier
	Title          string // Series title
	SortTitle      string // Title used for sorting
	LibraryID      string // Parent library ID
	Summary        string // Series synopsis
	Year           int    // First air year
	AddedAt        int64  // Unix timestamp when added to library
	UpdatedAt      int64  // Unix timestamp when last updated
	SeasonCount    int    // Total number of seasons; zero when the server doesn't say
	EpisodeCount   int    // Total number of episodes; zero when the server doesn't say
	UnwatchedCount int    // Number of unwatched episodes

	// Rating (0-10 scale, audience/community rating)
	Rating float64

	// Content rating (e.g., "TV-MA", "TV-PG")
	ContentRating string
}

// WatchStatus returns the watch status of the show
func (s Show) WatchStatus() WatchStatus {
	if s.UnwatchedCount == 0 {
		return WatchStatusWatched
	}
	if s.UnwatchedCount < s.EpisodeCount {
		return WatchStatusInProgress
	}
	return WatchStatusUnwatched
}

// ListItem interface implementation for Show

func (s *Show) GetID() string    { return s.ID }
func (s *Show) GetTitle() string { return s.Title }

// Season represents a season container
type Season struct {
	ID             string // Server-specific unique identifier
	ShowID         string // Parent show ID
	ShowTitle      string // Parent show name
	SeasonNum      int    // Season number (0 = Specials)
	Title          string // "Season 1" or custom name
	EpisodeCount   int    // Total number of episodes
	UnwatchedCount int    // Number of unwatched episodes
}

// WatchStatus returns the watch status of the season
func (s Season) WatchStatus() WatchStatus {
	if s.UnwatchedCount == 0 {
		return WatchStatusWatched
	}
	if s.UnwatchedCount < s.EpisodeCount {
		return WatchStatusInProgress
	}
	return WatchStatusUnwatched
}

// ListItem interface implementation for Season

func (s *Season) GetID() string    { return s.ID }
func (s *Season) GetTitle() string { return s.Title }

// LibraryType identifies the content a media server library holds.
type LibraryType string

const (
	LibraryMovie LibraryType = "movie"
	LibraryShow  LibraryType = "show"
	LibraryMixed LibraryType = "mixed"
)

// Library represents a media server library section
type Library struct {
	ID        string      // Server-specific unique identifier
	Name      string      // Display name
	Type      LibraryType // LibraryMovie, LibraryShow, or LibraryMixed
	UpdatedAt int64       // Server's contentChangedAt timestamp
}

// ListItem interface implementation for Library

func (l *Library) GetID() string    { return l.ID }
func (l *Library) GetTitle() string { return l.Name }

// Playlist represents a user playlist or list (including Kivo manual, smart,
// and built-in Watchlist lists).
type Playlist struct {
	ID        string        // Playlist or list identifier
	Title     string        // Display title
	ItemCount int           // Number of items in playlist
	Duration  time.Duration // Total duration of all items (0 when unknown)
	UpdatedAt int64         // Unix timestamp when last updated
	Smart     bool          // Rule-driven list: items cannot be manually added or removed
	BuiltIn   bool          // Server built-in list (e.g. Watchlist): cannot be deleted
}

// CanEdit reports whether items can be added or removed manually.
func (p Playlist) CanEdit() bool { return !p.Smart }

func (p Playlist) CanDelete() bool { return !p.BuiltIn }

func (p *Playlist) GetID() string    { return p.ID }
func (p *Playlist) GetTitle() string { return p.Title }

// WatchStatus represents the viewing state of media
type WatchStatus int

const (
	WatchStatusUnwatched WatchStatus = iota
	WatchStatusInProgress
	WatchStatusWatched
)

// ListItems widens a slice of entities without copying their values.
func ListItems[T ListItem](items []T) []ListItem {
	out := make([]ListItem, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

// LibraryItems widens a slice of libraries, pointing into the original slice.
func LibraryItems(libs []Library) []ListItem {
	items := make([]ListItem, len(libs))
	for i := range libs {
		items[i] = &libs[i]
	}
	return items
}

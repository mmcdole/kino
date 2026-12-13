package tui

import (
	"cmp"
	"strings"

	"github.com/mmcdole/kino/internal/media"
)

// sortField represents a field to sort by
type sortField int

const (
	sortDefault sortField = iota
	sortTitle
	sortDateAdded
	sortLastUpdated // shows only
	sortReleased
	sortDuration
	sortRating
	sortEpisodeNum
)

// String returns the display name for the sort field
func (f sortField) String() string {
	switch f {
	case sortTitle:
		return "Title"
	case sortDateAdded:
		return "Date Added"
	case sortLastUpdated:
		return "Last Updated"
	case sortReleased:
		return "Release Date"
	case sortDuration:
		return "Duration"
	case sortRating:
		return "Rating"
	case sortEpisodeNum:
		return "Episode #"
	default:
		return "Unknown"
	}
}

// sortDirection represents sort direction
type sortDirection int

const (
	sortAsc sortDirection = iota
	sortDesc
)

// defaultSortDirection returns the default sort direction for a field
func defaultSortDirection(field sortField) sortDirection {
	switch field {
	case sortTitle:
		return sortAsc // A-Z
	case sortEpisodeNum:
		return sortAsc // natural order
	default:
		return sortDesc // newest/highest/longest first
	}
}

// movieSortOptions returns the available sort options for movies
func movieSortOptions() []sortField {
	return []sortField{sortTitle, sortDateAdded, sortReleased, sortDuration, sortRating}
}

// showSortOptions returns the available sort options for shows
func showSortOptions() []sortField {
	return []sortField{sortTitle, sortDateAdded, sortLastUpdated, sortReleased, sortRating}
}

// episodeSortOptions returns the available sort options for episodes
func episodeSortOptions() []sortField {
	return []sortField{sortEpisodeNum, sortTitle, sortDuration, sortDateAdded, sortRating}
}

func sortKeyTitle(item media.ListItem) string {
	switch v := item.(type) {
	case *media.Item:
		if v.SortTitle != "" {
			return v.SortTitle
		}
	case *media.Show:
		if v.SortTitle != "" {
			return v.SortTitle
		}
	}
	return displayTitle(item)
}

func itemYear(item media.ListItem) int {
	switch v := item.(type) {
	case *media.Item:
		return v.Year
	case *media.Show:
		return v.Year
	default:
		return 0
	}
}

func itemAddedAt(item media.ListItem) int64 {
	switch v := item.(type) {
	case *media.Item:
		return v.AddedAt
	case *media.Show:
		return v.AddedAt
	default:
		return 0
	}
}

func itemUpdatedAt(item media.ListItem) int64 {
	switch v := item.(type) {
	case *media.Item:
		return v.UpdatedAt
	case *media.Show:
		return v.UpdatedAt
	case *media.Library:
		return v.UpdatedAt
	case *media.Playlist:
		return v.UpdatedAt
	default:
		return 0
	}
}

func itemRating(item media.ListItem) float64 {
	switch v := item.(type) {
	case *media.Item:
		return v.Rating
	case *media.Show:
		return v.Rating
	default:
		return 0
	}
}

func compareItems(field sortField, a, b media.ListItem) int {
	switch field {
	case sortTitle:
		return cmp.Compare(strings.ToLower(sortKeyTitle(a)), strings.ToLower(sortKeyTitle(b)))
	case sortDateAdded:
		return cmp.Compare(itemAddedAt(a), itemAddedAt(b))
	case sortLastUpdated:
		return cmp.Compare(itemUpdatedAt(a), itemUpdatedAt(b))
	case sortReleased:
		return cmp.Compare(itemYear(a), itemYear(b))
	case sortDuration:
		var da, db int64
		if v, ok := a.(*media.Item); ok {
			da = int64(v.Duration)
		} else if v, ok := a.(*media.Playlist); ok {
			da = int64(v.Duration)
		}
		if v, ok := b.(*media.Item); ok {
			db = int64(v.Duration)
		} else if v, ok := b.(*media.Playlist); ok {
			db = int64(v.Duration)
		}
		return cmp.Compare(da, db)
	case sortRating:
		return cmp.Compare(itemRating(a), itemRating(b))
	case sortEpisodeNum:
		ea, okA := a.(*media.Item)
		eb, okB := b.(*media.Item)
		if !okA || !okB {
			return 0
		}
		return cmp.Or(cmp.Compare(ea.SeasonNum, eb.SeasonNum), cmp.Compare(ea.EpisodeNum, eb.EpisodeNum))
	}
	return 0
}

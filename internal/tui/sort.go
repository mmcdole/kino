package tui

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

// mixedSortOptions returns the available sort options for mixed content
func mixedSortOptions() []sortField {
	return []sortField{sortTitle, sortDateAdded, sortReleased, sortDuration, sortRating}
}

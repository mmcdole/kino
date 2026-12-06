package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mmcdole/kino/internal/media"
)

// renderRow renders one item. The row's layout follows the item's type.
func (c *listColumn) renderRow(item media.ListItem, selected bool, width int) string {
	switch v := item.(type) {
	case *media.Library:
		return c.renderLibraryItem(*v, selected, width)
	case *media.Show:
		return c.renderShowItem(*v, selected, width)
	case *media.Season:
		return c.renderSeasonItem(*v, selected, width)
	case *media.Playlist:
		return c.renderPlaylistItem(*v, selected, width)
	case *media.Item:
		switch {
		case v.Type != media.TypeEpisode:
			return c.renderMovieItem(*v, selected, width)
		case c.opts.ShowParent:
			return c.renderEpisodeWithShow(*v, selected, width)
		default:
			return c.renderEpisodeItem(*v, selected, width)
		}
	}
	return ""
}

func (c *listColumn) renderLibraryItem(lib media.Library, selected bool, width int) string {
	// Get the summary and activity for this library (works for playlists too via playlistsLibraryID)
	state := c.libraryStates[lib.ID]

	var prefix string
	var prefixFg lipgloss.Color

	switch {
	case state.Activity.Visible:
		prefix = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " "
		prefixFg = plexOrange
	case state.Error != nil:
		prefix = "✗ "
		prefixFg = redColor
	default:
		prefix = "  "
		prefixFg = dimGray
	}

	title := lib.Name
	if c.showLibraryCounts && state.Summary.Known {
		title = fmt.Sprintf("%s (%d)", lib.Name, state.Summary.Count)
	}
	title = truncate(title, width-4)

	parts := []rowPart{
		{Text: prefix, Foreground: &prefixFg},
		{Text: title, Foreground: nil},
	}

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderMovieItem(item media.Item, selected bool, width int) string {
	var indicatorChar string
	var indicatorFg lipgloss.Color
	if c.showWatchStatus {
		indicatorChar, indicatorFg = mediaItemWatchIndicator(item)
	} else {
		indicatorChar = " "
	}

	title := item.Title
	if item.Year > 0 {
		title = fmt.Sprintf("%s (%d)", item.Title, item.Year)
	}

	// Available space: width - indicator(1) - space(1) - margins(2)
	availableForTitle := width - 4
	tag := c.sortTag(&item)
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	if availableForTitle < 5 {
		availableForTitle = 5
	}
	title = truncate(title, availableForTitle)

	parts := appendSortTag([]rowPart{
		{Text: indicatorChar, Foreground: &indicatorFg},
		{Text: " " + title, Foreground: nil},
	}, tag, width)

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderShowItem(show media.Show, selected bool, width int) string {
	var indicatorChar string
	var indicatorFg lipgloss.Color
	if c.showWatchStatus {
		indicatorChar, indicatorFg = watchIndicator(show.WatchStatus())
	} else {
		indicatorChar = " "
	}

	title := show.Title
	if show.Year > 0 {
		title = fmt.Sprintf("%s (%d)", show.Title, show.Year)
	}

	// Available space: width - indicator(1) - space(1) - margins(2)
	availableForTitle := width - 4
	tag := c.sortTag(&show)
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	if availableForTitle < 5 {
		availableForTitle = 5
	}
	title = truncate(title, availableForTitle)

	parts := appendSortTag([]rowPart{
		{Text: indicatorChar, Foreground: &indicatorFg},
		{Text: " " + title, Foreground: nil},
	}, tag, width)

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderSeasonItem(season media.Season, selected bool, width int) string {
	var indicatorChar string
	var indicatorFg lipgloss.Color
	if c.showWatchStatus {
		indicatorChar, indicatorFg = watchIndicator(season.WatchStatus())
	} else {
		indicatorChar = " "
	}

	title := seasonTitle(season)

	// Available space: width - indicator(1) - space(1) - margins(2)
	availableForTitle := width - 4
	if availableForTitle < 5 {
		availableForTitle = 5
	}
	title = truncate(title, availableForTitle)

	parts := []rowPart{
		{Text: indicatorChar, Foreground: &indicatorFg},
		{Text: " " + title, Foreground: nil},
	}

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderEpisodeItem(item media.Item, selected bool, width int) string {
	var indicatorChar string
	var indicatorFg lipgloss.Color
	if c.showWatchStatus {
		indicatorChar, indicatorFg = mediaItemWatchIndicator(item)
	} else {
		indicatorChar = " "
	}

	code := episodeCode(item)
	plexOrange := plexOrange

	// Available space: width - indicator(1) - space(1) - code - space(1) - margins(2)
	availableForTitle := width - 4 - len(code) - 1
	tag := c.sortTag(&item)
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	if availableForTitle < 5 {
		availableForTitle = 5
	}
	title := truncate(item.Title, availableForTitle)

	parts := appendSortTag([]rowPart{
		{Text: indicatorChar, Foreground: &indicatorFg},
		{Text: " " + code, Foreground: &plexOrange},
		{Text: " " + title, Foreground: nil},
	}, tag, width)

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderPlaylistItem(playlist media.Playlist, selected bool, width int) string {
	// Playlist icon and count
	prefix := "▶ "
	prefixFg := plexOrange

	title := playlist.Title
	countStr := fmt.Sprintf(" (%d)", playlist.ItemCount)

	// Available space: width - prefix(2) - count - margins(2)
	availableForTitle := width - 4 - len(countStr)
	if availableForTitle < 5 {
		availableForTitle = 5
	}
	title = truncate(title, availableForTitle)

	dimGray := dimGray
	parts := []rowPart{
		{Text: prefix, Foreground: &prefixFg},
		{Text: title, Foreground: nil},
		{Text: countStr, Foreground: &dimGray},
	}

	return renderListRow(parts, selected, width)
}

// renderEpisodeWithShow names the episode's show, for lists that mix shows.
func (c *listColumn) renderEpisodeWithShow(item media.Item, selected bool, width int) string {
	var indicatorChar string
	var indicatorFg lipgloss.Color
	if c.showWatchStatus {
		indicatorChar, indicatorFg = mediaItemWatchIndicator(item)
	} else {
		indicatorChar = " "
	}

	title := item.Title
	if item.Type == media.TypeEpisode && item.ShowTitle != "" {
		// Show episode with show context: "Show - S01E05 Title"
		title = fmt.Sprintf("%s - %s %s", item.ShowTitle, episodeCode(item), item.Title)
	} else if item.Year > 0 {
		title = fmt.Sprintf("%s (%d)", item.Title, item.Year)
	}

	// Available space: width - indicator(1) - space(1) - margins(2)
	availableForTitle := width - 4
	if availableForTitle < 5 {
		availableForTitle = 5
	}
	title = truncate(title, availableForTitle)

	parts := []rowPart{
		{Text: indicatorChar, Foreground: &indicatorFg},
		{Text: " " + title, Foreground: nil},
	}

	return renderListRow(parts, selected, width)
}

// watchIndicator returns the character and color for a watch status
func watchIndicator(status media.WatchStatus) (string, lipgloss.Color) {
	switch status {
	case media.WatchStatusWatched:
		return playedChar, greenColor
	case media.WatchStatusInProgress:
		return inProgressChar, plexOrange
	default:
		return unplayedChar, plexOrange
	}
}

// mediaItemWatchIndicator returns the character and color for a media item's watch status
func mediaItemWatchIndicator(item media.Item) (string, lipgloss.Color) {
	if item.IsPlayed {
		return playedChar, greenColor
	}
	if item.ViewOffset.Milliseconds() > 0 {
		return inProgressChar, plexOrange
	}
	return unplayedChar, plexOrange
}

// sortTag returns a right-aligned tag string for the current sort field, or "" if
// sorting by the default field or the value is zero/empty.
func (c *listColumn) sortTag(item media.ListItem) string {
	if c.view.sortField == sortTitle || c.view.sortField == sortEpisodeNum {
		return ""
	}

	switch c.view.sortField {
	case sortDuration:
		d := present(item).Duration
		if d <= 0 {
			return ""
		}
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if h > 0 {
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dm", m)
	case sortRating:
		r := present(item).Rating
		if r == 0 {
			return ""
		}
		return fmt.Sprintf("%.1f", r)
	case sortDateAdded, sortLastUpdated:
		var ts int64
		if c.view.sortField == sortDateAdded {
			ts = present(item).AddedAt
		} else {
			ts = present(item).UpdatedAt
		}
		if ts == 0 {
			return ""
		}
		return formatMonthYear(ts)
	case sortReleased:
		// Movie and show rows already include the year in the title
		if m, ok := item.(*media.Item); !ok || m.Type != media.TypeEpisode {
			return ""
		}
		y := present(item).Year
		if y == 0 {
			return ""
		}
		return fmt.Sprintf("%d", y)
	}
	return ""
}

// appendSortTag appends a right-aligned dim gray tag to the row parts.
// It calculates the gap needed to push the tag to the right edge within the given width.
func appendSortTag(parts []rowPart, tag string, width int) []rowPart {
	if tag == "" {
		return parts
	}
	used := 2 // left + right margin
	for _, p := range parts {
		used += lipgloss.Width(p.Text)
	}
	gap := width - used - len(tag)
	if gap < 1 {
		gap = 1
	}
	dimGray := dimGray
	return append(parts, rowPart{Text: strings.Repeat(" ", gap) + tag, Foreground: &dimGray})
}

// formatMonthYear formats a unix timestamp as "Jan 2006"
func formatMonthYear(ts int64) string {
	return time.Unix(ts, 0).Format("Jan 2006")
}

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
		return c.renderWatchedRow(v.WatchStatus(), titleWithYear(v.Title, v.Year), c.sortTag(v), selected, width)
	case *media.Season:
		return c.renderWatchedRow(v.WatchStatus(), seasonTitle(*v), "", selected, width)
	case *media.Playlist:
		return c.renderPlaylistItem(*v, selected, width)
	case *media.Item:
		switch {
		case v.Type != media.TypeEpisode:
			return c.renderWatchedRow(v.WatchStatus(), titleWithYear(v.Title, v.Year), c.sortTag(v), selected, width)
		case c.opts.ShowParent:
			title := titleWithYear(v.Title, v.Year)
			if v.ShowTitle != "" {
				title = fmt.Sprintf("%s - %s %s", v.ShowTitle, episodeCode(*v), v.Title)
			}
			return c.renderWatchedRow(v.WatchStatus(), title, "", selected, width)
		default:
			return c.renderEpisodeItem(*v, selected, width)
		}
	}
	return ""
}

func titleWithYear(title string, year int) string {
	if year > 0 {
		return fmt.Sprintf("%s (%d)", title, year)
	}
	return title
}

func (c *listColumn) renderLibraryItem(lib media.Library, selected bool, width int) string {
	// Get the summary and activity for this library (works for playlists too via playlistsLibraryID)
	state := c.libraryStates[lib.ID]

	var prefix string
	var prefixFg lipgloss.Color

	switch {
	case state.Activity.Visible:
		prefix = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " "
		prefixFg = accentColor
	case state.Error != nil:
		prefix = "✗ "
		prefixFg = errorColor
	default:
		prefix = "  "
		prefixFg = mutedColor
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

func (c *listColumn) watchPart(status media.WatchStatus) rowPart {
	if !c.showWatchStatus {
		return rowPart{Text: " "}
	}
	ch, fg := watchIndicator(status)
	return rowPart{Text: ch, Foreground: &fg}
}

func (c *listColumn) renderWatchedRow(status media.WatchStatus, title, tag string, selected bool, width int) string {
	// Available space: width - indicator(1) - space(1) - margins(2)
	availableForTitle := width - 4
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	title = truncate(title, max(5, availableForTitle))

	parts := appendSortTag([]rowPart{
		c.watchPart(status),
		{Text: " " + title, Foreground: nil},
	}, tag, width)

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderEpisodeItem(item media.Item, selected bool, width int) string {
	code := episodeCode(item)
	tag := c.sortTag(&item)

	// Available space: width - indicator(1) - space(1) - code - space(1) - margins(2)
	availableForTitle := width - 4 - len(code) - 1
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	title := truncate(item.Title, max(5, availableForTitle))

	parts := appendSortTag([]rowPart{
		c.watchPart(item.WatchStatus()),
		{Text: " " + code, Foreground: &accentColor},
		{Text: " " + title, Foreground: nil},
	}, tag, width)

	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderPlaylistItem(playlist media.Playlist, selected bool, width int) string {
	countStr := fmt.Sprintf(" (%d)", playlist.ItemCount)

	// Available space: width - prefix(2) - count - margins(2)
	title := truncate(playlist.Title, max(5, width-4-len(countStr)))

	parts := []rowPart{
		{Text: "▶ ", Foreground: &accentColor},
		{Text: title, Foreground: nil},
		{Text: countStr, Foreground: &mutedColor},
	}

	return renderListRow(parts, selected, width)
}

// watchIndicator returns the character and color for a watch status
func watchIndicator(status media.WatchStatus) (string, lipgloss.Color) {
	switch status {
	case media.WatchStatusWatched:
		return playedChar, successColor
	case media.WatchStatusInProgress:
		return inProgressChar, accentColor
	default:
		return unplayedChar, accentColor
	}
}

// sortTag returns a right-aligned tag string for the current sort field, or "" if
// sorting by the default field or the value is zero/empty.
func (c *listColumn) sortTag(item media.ListItem) string {
	switch c.list.sortField {
	case sortDuration:
		d := present(item).Duration
		if d <= 0 {
			return ""
		}
		return formatDuration(d)
	case sortRating:
		r := present(item).Rating
		if r == 0 {
			return ""
		}
		return fmt.Sprintf("%.1f", r)
	case sortDateAdded, sortLastUpdated:
		var ts int64
		if c.list.sortField == sortDateAdded {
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
	gap := max(1, width-used-len(tag))
	return append(parts, rowPart{Text: strings.Repeat(" ", gap) + tag, Foreground: &mutedColor})
}

// formatMonthYear formats a unix timestamp as "Jan 2006"
func formatMonthYear(ts int64) string {
	return time.Unix(ts, 0).Format("Jan 2006")
}

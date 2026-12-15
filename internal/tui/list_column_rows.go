package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mmcdole/kino/internal/media"
)

// renderRow renders one item. The row's layout follows the item's type.
func (c *listColumn) renderRow(item media.ListItem, state rowState, width int) string {
	switch v := item.(type) {
	case *media.Library:
		return c.renderLibraryItem(*v, state, width)
	case *media.Show:
		return c.renderWatchedRow(v.WatchStatus(), v.Title, v.Year, c.sortTag(v), state, width)
	case *media.Season:
		return c.renderWatchedRow(v.WatchStatus(), seasonTitle(*v), 0, "", state, width)
	case *media.Playlist:
		return c.renderPlaylistItem(*v, state, width)
	case *media.Item:
		switch {
		case v.Type != media.TypeEpisode:
			return c.renderWatchedRow(v.WatchStatus(), v.Title, v.Year, c.sortTag(v), state, width)
		case c.opts.ShowParent:
			title := v.Title
			if v.ShowTitle != "" {
				title = fmt.Sprintf("%s - %s %s", v.ShowTitle, episodeCode(*v), v.Title)
			}
			return c.renderWatchedRow(v.WatchStatus(), title, 0, "", state, width)
		default:
			return c.renderEpisodeItem(*v, state, width)
		}
	}
	return ""
}

func (c *listColumn) libraryLabel(id, name string) string {
	if st := c.libraryStatus[id]; c.showLibraryCounts && st != nil && st.known {
		return fmt.Sprintf("%s (%d)", name, st.count)
	}
	return name
}

func (c *listColumn) renderLibraryItem(lib media.Library, state rowState, width int) string {
	st := c.libraryStatus[lib.ID]

	prefix := "  "
	prefixFg := theme.mutedColor
	if st != nil {
		switch {
		case st.loading && st.showSpinner:
			prefix = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " "
			prefixFg = theme.accentColor
		case st.refreshed():
			prefix = "✓ "
			prefixFg = theme.successColor
		case st.err != nil:
			prefix = "✗ "
			prefixFg = theme.errorColor
		}
	}

	title := truncate(c.libraryLabel(lib.ID, lib.Name), width-4)

	parts := []rowPart{
		{Text: prefix, Foreground: &prefixFg},
		{Text: title},
	}
	// The status prefix doubles as the two-cell left margin.
	return renderRowParts(parts, state, width)
}

func (c *listColumn) watchPart(status media.WatchStatus) rowPart {
	if !c.showWatchStatus {
		return rowPart{Text: " "}
	}
	switch status {
	case media.WatchStatusWatched:
		return rowPart{Text: theme.watched, Foreground: &theme.mutedColor}
	case media.WatchStatusInProgress:
		return rowPart{Text: theme.inProgress, Foreground: &theme.accentColor}
	default:
		return rowPart{Text: " "}
	}
}

func (c *listColumn) renderWatchedRow(status media.WatchStatus, title string, year int, tag string, state rowState, width int) string {
	availableForTitle := width - 4
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	parts := []rowPart{
		c.watchPart(status),
		{Text: " " + truncate(title, availableForTitle)},
	}
	// Keep the whole title when only the year would be clipped.
	if year > 0 {
		suffix := fmt.Sprintf(" (%d)", year)
		if lipgloss.Width(title)+len(suffix) <= availableForTitle {
			parts = append(parts, rowPart{Text: suffix, Foreground: &theme.mutedColor})
		}
	}
	parts = appendSortTag(parts, tag, width)
	return renderListRow(parts, state, width)
}

func (c *listColumn) renderEpisodeItem(item media.Item, state rowState, width int) string {
	code := episodeCode(item)
	codeColor := theme.mutedColor
	if state == activeRow {
		codeColor = theme.accentColor
	}
	tag := c.sortTag(&item)

	availableForTitle := width - 4 - len(code) - 1
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	title := truncate(item.Title, max(5, availableForTitle))

	parts := appendSortTag([]rowPart{
		c.watchPart(item.WatchStatus()),
		{Text: " " + code, Foreground: &codeColor},
		{Text: " " + title},
	}, tag, width)
	return renderListRow(parts, state, width)
}

func (c *listColumn) renderPlaylistItem(playlist media.Playlist, state rowState, width int) string {
	countStr := fmt.Sprintf(" (%d)", playlist.ItemCount)
	title := truncate(playlist.Title, max(5, width-4-len(countStr)))
	icon := "≡ "
	if playlist.Smart {
		icon = "✦ "
	}

	parts := []rowPart{
		{Text: icon, Foreground: &theme.mutedColor},
		{Text: title},
		{Text: countStr, Foreground: &theme.mutedColor},
	}
	return renderListRow(parts, state, width)
}

// sortTag returns a right-aligned tag string for the active sort field.
func (c *listColumn) sortTag(item media.ListItem) string {
	switch c.sortField {
	case sortDuration:
		if v, ok := item.(*media.Item); ok && v.Duration > 0 {
			return formatDuration(v.Duration)
		}
	case sortRating:
		if r := itemRating(item); r != 0 {
			return fmt.Sprintf("%.1f", r)
		}
	case sortDateAdded:
		if ts := itemAddedAt(item); ts != 0 {
			return time.Unix(ts, 0).Format("Jan 2006")
		}
	case sortLastUpdated:
		if ts := itemUpdatedAt(item); ts != 0 {
			return time.Unix(ts, 0).Format("Jan 2006")
		}
	case sortReleased:
		// Movie and show rows already include the year in the title.
		if m, ok := item.(*media.Item); ok && m.Type == media.TypeEpisode && m.Year != 0 {
			return fmt.Sprintf("%d", m.Year)
		}
	}
	return ""
}

func appendSortTag(parts []rowPart, tag string, width int) []rowPart {
	if tag == "" {
		return parts
	}
	used := 2 // left + right margin
	for _, p := range parts {
		used += lipgloss.Width(p.Text)
	}
	gap := max(1, width-used-len(tag))
	return append(parts, rowPart{Text: strings.Repeat(" ", gap) + tag, Foreground: &theme.mutedColor})
}

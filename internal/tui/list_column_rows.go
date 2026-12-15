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

func (c *listColumn) libraryLabel(id, name string) string {
	if st := c.libraryStatus[id]; c.showLibraryCounts && st != nil && st.known {
		return fmt.Sprintf("%s (%d)", name, st.count)
	}
	return name
}

func (c *listColumn) renderLibraryItem(lib media.Library, selected bool, width int) string {
	st := c.libraryStatus[lib.ID]

	prefix := "  "
	prefixFg := mutedColor
	if st != nil {
		switch {
		case st.loading && st.showSpinner:
			prefix = spinnerFrames[c.spinnerFrame%len(spinnerFrames)] + " "
			prefixFg = accentColor
		case st.err != nil:
			prefix = "✗ "
			prefixFg = errorColor
		}
	}

	title := truncate(c.libraryLabel(lib.ID, lib.Name), width-4)

	parts := []rowPart{
		{Text: prefix, Foreground: &prefixFg},
		{Text: title},
	}
	// The status prefix doubles as the two-cell left margin.
	return renderRowParts(parts, selected, width)
}

func (c *listColumn) watchPart(status media.WatchStatus) rowPart {
	if !c.showWatchStatus {
		return rowPart{Text: " "}
	}
	ch, fg := watchIndicator(status)
	return rowPart{Text: ch, Foreground: &fg}
}

func (c *listColumn) renderWatchedRow(status media.WatchStatus, title, tag string, selected bool, width int) string {
	availableForTitle := width - 4
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	title = truncate(title, max(5, availableForTitle))

	parts := appendSortTag([]rowPart{
		c.watchPart(status),
		{Text: " " + title},
	}, tag, width)
	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderEpisodeItem(item media.Item, selected bool, width int) string {
	code := episodeCode(item)
	tag := c.sortTag(&item)

	availableForTitle := width - 4 - len(code) - 1
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	title := truncate(item.Title, max(5, availableForTitle))

	parts := appendSortTag([]rowPart{
		c.watchPart(item.WatchStatus()),
		{Text: " " + code, Foreground: &accentColor},
		{Text: " " + title},
	}, tag, width)
	return renderListRow(parts, selected, width)
}

func (c *listColumn) renderPlaylistItem(playlist media.Playlist, selected bool, width int) string {
	countStr := fmt.Sprintf(" (%d)", playlist.ItemCount)
	title := truncate(playlist.Title, max(5, width-4-len(countStr)))
	icon := "▶ "
	if playlist.Smart {
		icon = "✦ "
	}

	parts := []rowPart{
		{Text: icon, Foreground: &accentColor},
		{Text: title},
		{Text: countStr, Foreground: &mutedColor},
	}
	return renderListRow(parts, selected, width)
}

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
	return append(parts, rowPart{Text: strings.Repeat(" ", gap) + tag, Foreground: &mutedColor})
}

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mmcdole/kino/internal/media"
)

func (c *listColumn) rowTitle(item media.ListItem) string {
	if ep, ok := item.(*media.Item); ok && ep.Type == media.TypeEpisode && c.opts.ShowParent && ep.ShowTitle != "" {
		return fmt.Sprintf("%s - %s %s", ep.ShowTitle, episodeCode(*ep), ep.Title)
	}
	return displayTitle(item)
}

func (c *listColumn) renderRow(item media.ListItem, matches []int, state rowState, width int) string {
	title := rowPart{Text: c.rowTitle(item), Matches: matches}
	switch v := item.(type) {
	case *media.Library:
		return c.renderLibraryItem(*v, title, state, width)
	case *media.Show:
		return c.renderWatchedRow(v.WatchStatus(), title, v.Year, c.sortTag(v), state, width)
	case *media.Season:
		return c.renderWatchedRow(v.WatchStatus(), title, 0, "", state, width)
	case *media.Playlist:
		return c.renderPlaylistItem(*v, title, state, width)
	case *media.Item:
		if v.Type == media.TypeEpisode {
			if !c.opts.ShowParent {
				return c.renderEpisodeItem(*v, title, state, width)
			}
			return c.renderWatchedRow(v.WatchStatus(), title, 0, "", state, width)
		}
		return c.renderWatchedRow(v.WatchStatus(), title, v.Year, c.sortTag(v), state, width)
	}
	return ""
}

func (c *listColumn) libraryLabel(id, name string) string {
	if st := c.libraryStatus[id]; c.showLibraryCounts && st != nil && st.known {
		return fmt.Sprintf("%s (%d)", name, st.count)
	}
	return name
}

func (c *listColumn) renderLibraryItem(lib media.Library, title rowPart, state rowState, width int) string {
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

	title.Text = c.libraryLabel(lib.ID, lib.Name)
	title = title.truncated(width - 4)

	parts := []rowPart{
		{Text: prefix, Foreground: &prefixFg},
		title,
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

func (c *listColumn) renderWatchedRow(status media.WatchStatus, title rowPart, year int, tag string, state rowState, width int) string {
	availableForTitle := width - 4
	if tag != "" {
		availableForTitle -= len(tag) + 1
	}
	parts := []rowPart{
		c.watchPart(status),
		{Text: " "}, title.truncated(availableForTitle),
	}
	// Keep the whole title when only the year would be clipped.
	if year > 0 {
		suffix := fmt.Sprintf(" (%d)", year)
		if lipgloss.Width(title.Text)+len(suffix) <= availableForTitle {
			color := &theme.mutedColor
			if state == activeRow {
				color = &theme.textColor
			}
			parts = append(parts, rowPart{Text: suffix, Foreground: color})
		}
	}
	parts = appendSortTag(parts, tag, width)
	return renderListRow(parts, state, width)
}

func (c *listColumn) renderEpisodeItem(item media.Item, title rowPart, state rowState, width int) string {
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
	title = title.truncated(max(5, availableForTitle))

	parts := appendSortTag([]rowPart{
		c.watchPart(item.WatchStatus()),
		{Text: " " + code, Foreground: &codeColor},
		{Text: " "}, title,
	}, tag, width)
	return renderListRow(parts, state, width)
}

func (c *listColumn) renderPlaylistItem(playlist media.Playlist, title rowPart, state rowState, width int) string {
	countStr := fmt.Sprintf(" (%d)", playlist.ItemCount)
	title = title.truncated(max(5, width-4-len(countStr)))
	icon := "≡ "
	if playlist.Smart {
		icon = "✦ "
	}

	parts := []rowPart{
		{Text: icon, Foreground: &theme.mutedColor},
		title,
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

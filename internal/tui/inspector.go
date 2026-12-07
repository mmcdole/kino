package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

// inspectorContent holds the three-zone layout content.
type inspectorContent struct {
	header string // fixed top
	body   string // truncated middle
	footer string // fixed bottom
}

// inspector displays detailed metadata for the selected item.
type inspector struct {
	item          media.ListItem
	width         int
	height        int
	maxVisible    int
	libraryStates map[string]collectionFeedback
}

// SetItem sets the item to display.
func (i *inspector) SetItem(item media.ListItem) {
	i.item = item
}

// SetLibraryStates sets the library summaries and activity for displaying item counts.
func (i *inspector) SetLibraryStates(states map[string]collectionFeedback) {
	i.libraryStates = states
}

// SetSize updates the component dimensions.
func (i *inspector) SetSize(width, height int) {
	i.width = width
	i.height = height
	// Reserve border, title line, and blank line below title.
	i.maxVisible = max(1, height-borderHeight-2)
}

// View renders the component.
func (i inspector) View() string {
	style := inactiveBorder

	// Border takes 2 chars (1 each side), leave 1 char safety margin.
	contentWidth := max(10, i.width-3)
	content := i.renderInspector(contentWidth)

	// Title line (styled, matching other columns).
	titleLine := accentStyle.Render(truncate("Info", contentWidth))

	// Three-zone layout: fixed header, truncated body, bottom-pinned footer.
	headerLines := splitLines(content.header)
	footerLines := splitLines(content.footer)
	bodyLines := splitLines(content.body)

	availableForBody := max(1, i.maxVisible-len(headerLines)-len(footerLines))
	visibleBody := bodyLines
	if len(visibleBody) > availableForBody {
		visibleBody = append([]string(nil), bodyLines[:availableForBody]...)
		last := visibleBody[availableForBody-1]
		visibleBody[availableForBody-1] = ansi.Truncate(last, max(1, contentWidth-1), "") + "…"
	}

	var parts []string
	parts = append(parts, titleLine, "")

	if len(headerLines) > 0 && content.header != "" {
		parts = append(parts, strings.Join(headerLines, "\n"))
	}
	if len(visibleBody) > 0 {
		parts = append(parts, strings.Join(visibleBody, "\n"))
	}
	for j := len(visibleBody); j < availableForBody; j++ {
		parts = append(parts, "")
	}
	if len(footerLines) > 0 && content.footer != "" {
		parts = append(parts, strings.Join(footerLines, "\n"))
	}

	rendered := strings.Join(parts, "\n")

	// Subtract frame (border) size so total rendered size equals i.width x i.height.
	frameW, frameH := style.GetFrameSize()

	return style.
		Width(i.width - frameW).
		Height(i.height - frameH).
		Render(rendered)
}

// renderInspector renders the inspector panel content as three zones
func (i inspector) renderInspector(width int) inspectorContent {
	switch v := i.item.(type) {
	case *media.Item:
		return inspectorContent{
			header: renderMediaHeader(*v, width),
			body:   renderSummary(v.Summary, width),
			footer: renderMediaFooter(*v, width),
		}
	case *media.Show:
		return i.renderShowInspector(*v, width)
	case *media.Season:
		return inspectorContent{header: i.renderSeasonInspector(*v, width)}
	case *media.Library:
		return inspectorContent{body: i.renderLibraryInspector(v, width)}
	case *media.Playlist:
		return inspectorContent{body: i.renderPlaylistInspector(*v, width)}
	default:
		return inspectorContent{body: dimStyle.Render("No item selected")}
	}
}

func renderRating(rating float64) string {
	text := fmt.Sprintf("★ %.1f", rating)
	switch {
	case rating >= 7:
		return successStyle.Render(text)
	case rating >= 5:
		return accentStyle.Render(text)
	default:
		return errorStyle.Render(text)
	}
}

func renderSummary(summary string, width int) string {
	if summary == "" {
		return ""
	}
	return subtitleStyle.Render(wordWrap(summary, min(width-2, 80)))
}

func renderEpisodeProgress(total, unwatched int) string {
	watched := total - unwatched
	progress := 0.0
	if total > 0 {
		progress = float64(watched) / float64(total) * 100
	}
	return dimStyle.Render(fmt.Sprintf("Progress: %.0f%% (%d/%d)", progress, watched, total))
}

func renderMediaHeader(item media.Item, width int) string {
	var b strings.Builder

	// Title
	title := item.Title
	if item.Type == media.TypeEpisode {
		title = fmt.Sprintf("%s - %s", episodeCode(item), item.Title)
	}
	b.WriteString(titleStyle.Render(truncate(title, width)))
	b.WriteString("\n")

	// Show title for episodes
	if item.ShowTitle != "" {
		b.WriteString(subtitleStyle.Render(truncate(item.ShowTitle, width)))
		b.WriteString("\n")
	}

	// Meta line: Year • Duration • Content Rating
	var metaParts []string
	if item.Year > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d", item.Year))
	}
	metaParts = append(metaParts, formatDuration(item.Duration))
	if item.ContentRating != "" {
		metaParts = append(metaParts, item.ContentRating)
	}
	b.WriteString(dimStyle.Render(strings.Join(metaParts, " · ")))
	b.WriteString("\n")

	// Rating and watch status grouped left
	var statusParts []string
	if item.Rating > 0 {
		statusParts = append(statusParts, renderRating(item.Rating))
	}

	switch item.WatchStatus() {
	case media.WatchStatusWatched:
		statusParts = append(statusParts, successStyle.Render("✓ Watched"))
	case media.WatchStatusInProgress:
		statusParts = append(statusParts, accentStyle.Render(fmt.Sprintf("◐ %s", clockDuration(item.ViewOffset))))
	case media.WatchStatusUnwatched:
		statusParts = append(statusParts, dimStyle.Render("○ Unwatched"))
	}

	if len(statusParts) > 0 {
		b.WriteString(strings.Join(statusParts, "   "))
	}

	return strings.TrimRight(b.String(), "\n")
}

func renderMediaFooter(item media.Item, width int) string {
	hasTech := item.VideoCodec != "" || item.AudioCodec != "" ||
		item.Container != "" || item.FileSize > 0

	if !hasTech {
		return ""
	}

	var b strings.Builder

	// Separator
	separator := strings.Repeat("─", width)
	b.WriteString(dimStyle.Render(separator))
	b.WriteString("\n")

	// Row 1: container | video codec | resolution
	row1c1 := ""
	if item.Container != "" {
		row1c1 = strings.ToUpper(item.Container)
	}
	row1c2 := item.VideoCodec
	row1c3 := resolution(item)

	// Row 2: audio codec | channel layout | filesize (or bitrate)
	row2c1 := item.AudioCodec
	row2c2 := channelLayout(item)
	row2c3 := ""
	if fs := formattedFileSize(item); fs != "" {
		row2c3 = fs
	} else if item.Bitrate >= 1000 {
		row2c3 = fmt.Sprintf("%.1f Mbps", float64(item.Bitrate)/1000)
	}

	// Calculate column widths from content across both rows
	col1W := len(row1c1)
	if len(row2c1) > col1W {
		col1W = len(row2c1)
	}
	col2W := len(row1c2)
	if len(row2c2) > col2W {
		col2W = len(row2c2)
	}

	// Dynamic gap: distribute leftover space, clamped to [1, 4]
	totalText := col1W + col2W + len(row1c3)
	if t2 := col1W + col2W + len(row2c3); t2 > totalText {
		totalText = t2
	}
	gap := (width - totalText - 2) / 2
	if gap < 1 {
		gap = 1
	}
	if gap > 4 {
		gap = 4
	}
	spacer := strings.Repeat(" ", gap)

	padTo := func(s string, w int) string {
		if len(s) >= w {
			return s
		}
		return s + strings.Repeat(" ", w-len(s))
	}

	b.WriteString(dimStyle.Render(padTo(row1c1, col1W) + spacer + padTo(row1c2, col2W) + spacer + row1c3))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render(padTo(row2c1, col1W) + spacer + padTo(row2c2, col2W) + spacer + row2c3))

	return strings.TrimRight(b.String(), "\n")
}

func (i inspector) renderShowInspector(show media.Show, width int) inspectorContent {
	var header strings.Builder

	// Title
	header.WriteString(titleStyle.Render(truncate(show.Title, width)))
	header.WriteString("\n")

	// Meta line: Year • Content Rating
	var metaParts []string
	if show.Year > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d", show.Year))
	}
	if show.ContentRating != "" {
		metaParts = append(metaParts, show.ContentRating)
	}
	if len(metaParts) > 0 {
		header.WriteString(dimStyle.Render(strings.Join(metaParts, " · ")))
		header.WriteString("\n")
	}

	// Rating
	if show.Rating > 0 {
		header.WriteString(renderRating(show.Rating))
		header.WriteString("\n")
	}

	// Season/Episode counts and progress; a server may give only the
	// unwatched count
	if show.SeasonCount > 0 {
		header.WriteString(dimStyle.Render(fmt.Sprintf("Seasons: %d", show.SeasonCount)))
		header.WriteString("\n")
	}
	if show.EpisodeCount == 0 {
		header.WriteString(dimStyle.Render(fmt.Sprintf("Unwatched episodes: %d", show.UnwatchedCount)))
	} else {
		header.WriteString(dimStyle.Render(fmt.Sprintf("Episodes: %d", show.EpisodeCount)))
		header.WriteString("\n")
		header.WriteString(renderEpisodeProgress(show.EpisodeCount, show.UnwatchedCount))
	}

	return inspectorContent{
		header: strings.TrimRight(header.String(), "\n"),
		body:   renderSummary(show.Summary, width),
	}
}

func (i inspector) renderSeasonInspector(season media.Season, width int) string {
	var b strings.Builder

	// Title
	b.WriteString(titleStyle.Render(truncate(seasonTitle(season), width)))
	b.WriteString("\n")

	// Show title
	b.WriteString(subtitleStyle.Render(truncate(season.ShowTitle, width)))
	b.WriteString("\n")

	// Episode count
	b.WriteString(dimStyle.Render(fmt.Sprintf("Episodes: %d", season.EpisodeCount)))
	b.WriteString("\n")

	// Progress
	b.WriteString(renderEpisodeProgress(season.EpisodeCount, season.UnwatchedCount))

	return b.String()
}

func (i inspector) renderLibraryInspector(lib *media.Library, width int) string {
	var b strings.Builder

	// Handle synthetic "Playlists" entry
	if lib.ID == playlistsLibraryID {
		b.WriteString(titleStyle.Render(truncate(lib.Name, width)))
		b.WriteString("\n\n")
		b.WriteString(dimStyle.Render("Browse and manage your playlists"))
		b.WriteString("\n")
		b.WriteString(i.renderLibraryFeedback(lib.ID))
		b.WriteString("\n\n")
		b.WriteString(subtitleStyle.Render("Press Enter to browse"))
		return b.String()
	}

	// Library name as title
	b.WriteString(titleStyle.Render(truncate(lib.Name, width)))
	b.WriteString("\n\n")

	// Library type
	var typeLabel string
	switch lib.Type {
	case media.LibraryShow:
		typeLabel = "TV Shows"
	case media.LibraryMixed:
		typeLabel = "Mixed"
	default:
		typeLabel = "Movies"
	}
	b.WriteString(dimStyle.Render(fmt.Sprintf("Type: %s", typeLabel)))
	b.WriteString("\n")

	b.WriteString(i.renderLibraryFeedback(lib.ID))

	b.WriteString("\n")
	b.WriteString(subtitleStyle.Render("Press Enter to browse"))

	return b.String()
}

func (i inspector) renderPlaylistInspector(playlist media.Playlist, width int) string {
	var b strings.Builder

	// Playlist name as title
	b.WriteString(titleStyle.Render(truncate(playlist.Title, width)))
	b.WriteString("\n\n")

	b.WriteString(dimStyle.Render("Type: Video Playlist"))
	b.WriteString("\n")

	// Item count
	b.WriteString(dimStyle.Render(fmt.Sprintf("Items: %d", playlist.ItemCount)))
	b.WriteString("\n")

	// Duration
	if playlist.Duration > 0 {
		b.WriteString(dimStyle.Render("Duration: " + formatDuration(playlist.Duration)))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(subtitleStyle.Render("Press Enter to browse"))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("n: New Playlist"))
	b.WriteString("\n")
	b.WriteString(dimStyle.Render("x: Delete Playlist"))

	return b.String()
}

// splitLines splits a string into lines, returning empty slice for empty string
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// renderLibraryFeedback uses the same summary as the library row. Progress is
// labeled separately so a partial download is never mistaken for the item count.
func (i inspector) renderLibraryFeedback(id string) string {
	state := i.libraryStates[id]
	var b strings.Builder
	if state.Summary.Known {
		label := fmt.Sprintf("Items: %d", state.Summary.Count)
		if state.Summary.Stale {
			label += " (cached)"
		}
		b.WriteString(dimStyle.Render(label) + "\n")
	}
	if state.Activity.Visible {
		label := "Refreshing..."
		if state.Activity.Total > 0 {
			label = fmt.Sprintf("Loading: %d/%d", state.Activity.Loaded, state.Activity.Total)
		}
		b.WriteString(dimStyle.Render(label) + "\n")
	} else if state.Error != nil {
		b.WriteString(errorStyle.Render("Refresh failed · r to retry") + "\n")
	}
	return b.String()
}

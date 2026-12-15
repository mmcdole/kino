package tui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"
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
	summaries     map[string]string // fetched synopses by ID, empty when none
	width         int
	height        int
	libraryStatus map[string]*libraryStatus
}

// setSize updates the component dimensions.
func (i *inspector) setSize(width, height int) {
	i.width = width
	i.height = height
}

// view measures wrapped rows before adding the border. Lip Gloss treats
// Height as a minimum, so even one extra row scrolls the whole terminal.
func (i *inspector) view(item media.ListItem, style panelStyle) string {
	frame := style.frame.Padding(0, 1)
	frameW, frameH := frame.GetFrameSize()
	width := max(1, i.width-frameW)
	height := max(1, i.height-frameH)
	content := i.renderInspector(item, max(1, width-1))

	lines := make([]string, height)
	lines[0] = style.heading.Render(truncate("Info", width))
	space := lines[min(2, height):] // leave a blank line after the title
	headerHeight := copy(space, wrappedLines(content.header, width))
	space = space[headerHeight:]

	footer := wrappedLines(content.footer, width)
	bodyHeight := max(0, len(space)-len(footer))
	copy(space[bodyHeight:], footer)

	body := wrappedLines(content.body, width)
	if headerHeight > 0 && len(body) > 0 && bodyHeight > 2 {
		space = space[1:]
		bodyHeight--
	}
	copy(space[:bodyHeight], body)
	if bodyHeight > 0 && len(body) > bodyHeight {
		last := bodyHeight - 1
		space[last] = ansi.Truncate(space[last], width-1, "") + "…"
	}

	return frame.Width(width + frame.GetHorizontalPadding()).Render(strings.Join(lines, "\n"))
}

// renderInspector renders the inspector panel content as three zones
func (i inspector) renderInspector(item media.ListItem, width int) inspectorContent {
	switch v := item.(type) {
	case *media.Item:
		return inspectorContent{
			header: renderMediaHeader(*v, width),
			body:   i.renderSummary(v.ID, v.Summary, width),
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
		return inspectorContent{body: theme.dimStyle.Render("No item selected")}
	}
}

func renderRating(rating float64) string {
	text := fmt.Sprintf("★ %.1f", rating)
	switch {
	case rating >= 7:
		return theme.successStyle.Render(text)
	case rating >= 5:
		return theme.accentStyle.Render(text)
	default:
		return theme.errorStyle.Render(text)
	}
}

func (i inspector) renderSummary(id, summary string, width int) string {
	summary = cmp.Or(summary, i.summaries[id])
	if summary == "" {
		return ""
	}
	return theme.subtitleStyle.Render(wordWrap(summary, min(width-2, 80)))
}

func renderEpisodeProgress(total, unwatched int) string {
	watched := total - unwatched
	progress := 0.0
	if total > 0 {
		progress = float64(watched) / float64(total) * 100
	}
	return theme.dimStyle.Render(fmt.Sprintf("Progress: %.0f%% (%d/%d)", progress, watched, total))
}

func inspectorTitle(title string, width int) string {
	lines := strings.SplitN(cellbuf.Wrap(title, width, ""), "\n", 3)
	if len(lines) > 2 {
		lines = lines[:2]
		lines[1] = ansi.Truncate(lines[1], width-1, "") + "…"
	}
	for i, line := range lines {
		lines[i] = theme.titleStyle.Render(line)
	}
	return strings.Join(lines, "\n")
}

func renderMediaHeader(item media.Item, width int) string {
	var b strings.Builder

	// Title
	title := item.Title
	if item.Type == media.TypeEpisode {
		title = fmt.Sprintf("%s - %s", episodeCode(item), item.Title)
	}
	b.WriteString(inspectorTitle(title, width))
	b.WriteString("\n")

	// Show title for episodes
	if item.ShowTitle != "" {
		b.WriteString(theme.subtitleStyle.Render(truncate(item.ShowTitle, width)))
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
	b.WriteString(theme.dimStyle.Render(strings.Join(metaParts, " · ")))
	b.WriteString("\n")

	// Rating and watch status grouped left
	var statusParts []string
	if item.Rating > 0 {
		statusParts = append(statusParts, renderRating(item.Rating))
	}

	switch item.WatchStatus() {
	case media.WatchStatusWatched:
		statusParts = append(statusParts, theme.successStyle.Render(theme.watched+" Watched"))
	case media.WatchStatusInProgress:
		statusParts = append(statusParts, theme.accentStyle.Render(theme.inProgress+" "+clockDuration(item.ViewOffset)))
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
	b.WriteString(theme.dimStyle.Render(separator))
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

	b.WriteString(theme.dimStyle.Render(padTo(row1c1, col1W) + spacer + padTo(row1c2, col2W) + spacer + row1c3))
	b.WriteString("\n")
	b.WriteString(theme.dimStyle.Render(padTo(row2c1, col1W) + spacer + padTo(row2c2, col2W) + spacer + row2c3))

	return strings.TrimRight(b.String(), "\n")
}

func (i inspector) renderShowInspector(show media.Show, width int) inspectorContent {
	var header strings.Builder

	// Title
	header.WriteString(inspectorTitle(show.Title, width))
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
		header.WriteString(theme.dimStyle.Render(strings.Join(metaParts, " · ")))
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
		header.WriteString(theme.dimStyle.Render(fmt.Sprintf("Seasons: %d", show.SeasonCount)))
		header.WriteString("\n")
	}
	if show.EpisodeCount == 0 {
		header.WriteString(theme.dimStyle.Render(fmt.Sprintf("%d unwatched episodes", show.UnwatchedCount)))
	} else {
		header.WriteString(theme.dimStyle.Render(fmt.Sprintf("Episodes: %d", show.EpisodeCount)))
		header.WriteString("\n")
		header.WriteString(renderEpisodeProgress(show.EpisodeCount, show.UnwatchedCount))
	}

	return inspectorContent{
		header: strings.TrimRight(header.String(), "\n"),
		body:   i.renderSummary(show.ID, show.Summary, width),
	}
}

func (i inspector) renderSeasonInspector(season media.Season, width int) string {
	var b strings.Builder

	// Title
	b.WriteString(theme.titleStyle.Render(truncate(seasonTitle(season), width)))
	b.WriteString("\n")

	// Show title
	b.WriteString(theme.subtitleStyle.Render(truncate(season.ShowTitle, width)))
	b.WriteString("\n")

	// Episode count
	b.WriteString(theme.dimStyle.Render(fmt.Sprintf("Episodes: %d", season.EpisodeCount)))
	b.WriteString("\n")

	// Progress
	b.WriteString(renderEpisodeProgress(season.EpisodeCount, season.UnwatchedCount))

	return b.String()
}

func (i inspector) renderLibraryInspector(lib *media.Library, width int) string {
	var b strings.Builder

	// Handle synthetic "Playlists" entry
	if lib.ID == playlistsLibraryID {
		b.WriteString(theme.titleStyle.Render(truncate(lib.Name, width)))
		b.WriteString("\n\n")
		b.WriteString(theme.dimStyle.Render("Browse and manage your playlists"))
		b.WriteString("\n")
		b.WriteString(i.renderLibraryStatus(lib.ID))
		b.WriteString("\n\n")
		b.WriteString(theme.subtitleStyle.Render("Press Enter to browse"))
		return b.String()
	}

	// Library name as title
	b.WriteString(theme.titleStyle.Render(truncate(lib.Name, width)))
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
	b.WriteString(theme.dimStyle.Render(fmt.Sprintf("Type: %s", typeLabel)))
	b.WriteString("\n")

	b.WriteString(i.renderLibraryStatus(lib.ID))

	b.WriteString("\n")
	b.WriteString(theme.subtitleStyle.Render("Press Enter to browse"))

	return b.String()
}

func (i inspector) renderPlaylistInspector(playlist media.Playlist, width int) string {
	var b strings.Builder

	// Playlist name as title
	b.WriteString(theme.titleStyle.Render(truncate(playlist.Title, width)))
	b.WriteString("\n\n")

	typeLabel := "Video Playlist"
	switch {
	case playlist.Smart:
		typeLabel = "Smart List"
	case playlist.BuiltIn:
		typeLabel = "Built-in List"
	}
	b.WriteString(theme.dimStyle.Render("Type: " + typeLabel))
	b.WriteString("\n")

	// Item count
	b.WriteString(theme.dimStyle.Render(fmt.Sprintf("Items: %d", playlist.ItemCount)))
	b.WriteString("\n")

	// Duration
	if playlist.Duration > 0 {
		b.WriteString(theme.dimStyle.Render("Duration: " + formatDuration(playlist.Duration)))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(theme.subtitleStyle.Render("Press Enter to browse"))
	b.WriteString("\n")
	b.WriteString(theme.dimStyle.Render("n: New Playlist"))
	if playlist.CanDelete() {
		b.WriteString("\n")
		b.WriteString(theme.dimStyle.Render("x: Delete Playlist"))
	}

	return b.String()
}

func wrappedLines(s string, width int) []string {
	if s == "" {
		return nil
	}
	return strings.Split(cellbuf.Wrap(s, width, ""), "\n")
}

// renderLibraryStatus shows a library's item count, refresh status, or error.
func (i inspector) renderLibraryStatus(id string) string {
	st := i.libraryStatus[id]
	if st == nil {
		return ""
	}
	var b strings.Builder
	if st.known {
		label := fmt.Sprintf("Items: %d", st.count)
		if st.stale {
			label += " (cached)"
		}
		b.WriteString(theme.dimStyle.Render(label) + "\n")
	}
	if st.loading && st.showSpinner {
		b.WriteString(theme.dimStyle.Render("Refreshing...") + "\n")
	} else if st.err != nil {
		b.WriteString(theme.errorStyle.Render("Refresh failed · r to retry") + "\n")
	}
	return b.String()
}

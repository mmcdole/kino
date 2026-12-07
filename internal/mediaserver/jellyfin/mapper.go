package jellyfin

import (
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver"
)

// mapLibraries converts Jellyfin virtual folders to media libraries.
func mapLibraries(items []baseItem) []media.Library {
	libraries := make([]media.Library, 0, len(items))
	for _, item := range items {
		var libType media.LibraryType
		switch item.CollectionType {
		case "movies":
			libType = media.LibraryMovie
		case "tvshows":
			libType = media.LibraryShow
		case "mixed", "":
			libType = media.LibraryMixed
		default:
			continue
		}
		libraries = append(libraries, media.Library{
			ID:        item.ID,
			Name:      item.Name,
			Type:      libType,
			UpdatedAt: parseUnixTime(item.DateCreated),
		})
	}
	return libraries
}

// mapMovies converts Jellyfin items to media items (movies).
func mapMovies(items []baseItem, libID string) []*media.Item {
	movies := make([]*media.Item, 0, len(items))
	for _, item := range items {
		if item.Type != "Movie" {
			continue
		}
		movie := mapItem(item, media.TypeMovie, libID)
		movies = append(movies, &movie)
	}
	return movies
}

// mapEpisodes converts Jellyfin items to media items (episodes).
func mapEpisodes(items []baseItem) []*media.Item {
	episodes := make([]*media.Item, 0, len(items))
	for _, item := range items {
		if item.Type != "Episode" {
			continue
		}
		ep := mapItem(item, media.TypeEpisode, "")
		episodes = append(episodes, &ep)
	}
	return episodes
}

// mapVideoItems converts Jellyfin items to playable media items (movies and episodes).
func mapVideoItems(items []baseItem) []*media.Item {
	result := make([]*media.Item, 0, len(items))
	for _, item := range items {
		switch item.Type {
		case "Movie":
			movie := mapItem(item, media.TypeMovie, "")
			result = append(result, &movie)
		case "Episode":
			episode := mapItem(item, media.TypeEpisode, "")
			result = append(result, &episode)
		}
	}
	return result
}

func mapItem(item baseItem, kind media.Type, libID string) media.Item {
	created := parseUnixTime(item.DateCreated)
	if libID == "" && kind == media.TypeMovie {
		libID = item.ParentID
	}
	mi := media.Item{
		ID:            item.ID,
		Title:         item.Name,
		SortTitle:     item.SortName,
		LibraryID:     libID,
		Summary:       item.Overview,
		Year:          item.ProductionYear,
		AddedAt:       created,
		UpdatedAt:     created,
		Duration:      ticksToDuration(item.RunTimeTicks),
		Rating:        item.CommunityRating,
		Type:          kind,
		ContentRating: mediaserver.ContentRating(item.OfficialRating),
		Container:     mediaserver.Container(item.Container),
	}
	if kind == media.TypeEpisode {
		mi.ShowTitle = item.SeriesName
		mi.ShowID = item.SeriesID
		mi.SeasonNum = item.ParentIndexNumber
		mi.EpisodeNum = item.IndexNumber
		mi.ParentID = item.SeasonID
	}
	if mi.SortTitle == "" {
		mi.SortTitle = mi.Title
	}
	if item.UserData != nil {
		mi.IsPlayed = item.UserData.Played
		mi.ViewOffset = ticksToDuration(item.UserData.PlaybackPositionTicks)
	}
	applyMediaInfo(&mi, item)
	return mi
}

// applyMediaInfo fills codec, channel, bitrate, resolution, and file size from
// Jellyfin's MediaSources / MediaStreams in one pass.
func applyMediaInfo(mi *media.Item, item baseItem) {
	hasSources := len(item.MediaSources) > 0
	if hasSources {
		mi.FileSize = item.MediaSources[0].Size
	}
	visit := func(s mediaStream) {
		switch s.Type {
		case "Video":
			if mi.VideoCodec == "" {
				mi.VideoCodec = mediaserver.VideoCodec(s.Codec)
			}
			if hasSources && mi.Bitrate == 0 && s.BitRate > 0 {
				mi.Bitrate = s.BitRate / 1000
			}
			if hasSources && mi.Width == 0 && s.Width > 0 {
				mi.Width, mi.Height = s.Width, s.Height
			}
		case "Audio":
			if mi.AudioCodec == "" {
				mi.AudioCodec = mediaserver.AudioCodec(s.Codec)
				mi.AudioChannels = s.Channels
			}
		}
	}
	for _, src := range item.MediaSources {
		for _, s := range src.MediaStreams {
			visit(s)
		}
	}
	for _, s := range item.MediaStreams {
		visit(s)
	}
}

// mapShows converts Jellyfin items to media shows.
func mapShows(items []baseItem, libID string) []*media.Show {
	shows := make([]*media.Show, 0, len(items))
	for _, item := range items {
		if item.Type != "Series" {
			continue
		}
		show := mapShow(item, libID)
		shows = append(shows, &show)
	}
	return shows
}

func mapShow(item baseItem, libID string) media.Show {
	if libID == "" {
		libID = item.ParentID
	}
	created := parseUnixTime(item.DateCreated)
	updated := parseUnixTime(item.DateLastMediaAdded)
	if updated == 0 {
		updated = created
	}
	show := media.Show{
		ID:            item.ID,
		Title:         item.Name,
		SortTitle:     item.SortName,
		LibraryID:     libID,
		Summary:       item.Overview,
		Year:          item.ProductionYear,
		AddedAt:       created,
		UpdatedAt:     updated,
		SeasonCount:   item.ChildCount,
		EpisodeCount:  item.RecursiveItemCount,
		Rating:        item.CommunityRating,
		ContentRating: mediaserver.ContentRating(item.OfficialRating),
	}
	if show.SortTitle == "" {
		show.SortTitle = show.Title
	}
	if item.UserData != nil {
		show.UnwatchedCount = item.UserData.UnplayedItemCount
	}
	return show
}

// mapSeasons converts Jellyfin items to media seasons.
func mapSeasons(items []baseItem) []*media.Season {
	seasons := make([]*media.Season, 0, len(items))
	for _, item := range items {
		if item.Type != "Season" {
			continue
		}
		season := media.Season{
			ID:           item.ID,
			ShowID:       item.SeriesID,
			ShowTitle:    item.SeriesName,
			SeasonNum:    item.IndexNumber,
			Title:        item.Name,
			EpisodeCount: item.ChildCount,
		}
		if item.UserData != nil {
			season.UnwatchedCount = item.UserData.UnplayedItemCount
		}
		seasons = append(seasons, &season)
	}
	return seasons
}

// mapPlaylists converts Jellyfin items to media playlists.
func mapPlaylists(items []baseItem) []*media.Playlist {
	playlists := make([]*media.Playlist, 0, len(items))
	for _, item := range items {
		if item.Type != "Playlist" {
			continue
		}
		p := media.Playlist{
			ID:        item.ID,
			Title:     item.Name,
			ItemCount: item.ChildCount,
			Duration:  ticksToDuration(item.RunTimeTicks),
			UpdatedAt: parseUnixTime(item.DateCreated),
		}
		playlists = append(playlists, &p)
	}
	return playlists
}

// mapLibraryContent converts Jellyfin items to media.ListItem for mixed libraries.
func mapLibraryContent(items []baseItem, libID string) []media.ListItem {
	result := make([]media.ListItem, 0, len(items))
	for _, item := range items {
		switch item.Type {
		case "Movie":
			movie := mapItem(item, media.TypeMovie, libID)
			result = append(result, &movie)
		case "Series":
			show := mapShow(item, libID)
			result = append(result, &show)
		}
	}
	return result
}

// ticksToDuration converts Jellyfin 100-nanosecond ticks to time.Duration.
func ticksToDuration(ticks int64) time.Duration {
	return time.Duration(ticks * 100)
}

func parseUnixTime(ts string) int64 {
	if ts == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return 0
	}
	return t.Unix()
}

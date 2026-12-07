package plex

import (
	"strconv"
	"time"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver/normalize"
)

// mapLibraries converts Plex directories to media libraries.
func mapLibraries(dirs []directory) []media.Library {
	libraries := make([]media.Library, 0, len(dirs))
	for _, d := range dirs {
		var libType media.LibraryType
		switch d.Type {
		case "movie":
			libType = media.LibraryMovie
		case "show":
			libType = media.LibraryShow
		default:
			continue
		}
		libraries = append(libraries, media.Library{
			ID:        d.Key,
			Name:      d.Title,
			Type:      libType,
			UpdatedAt: d.ContentChangedAt,
		})
	}
	return libraries
}

// mapMovies converts Plex metadata to media items (movies).
func mapMovies(metadata []metadataItem) []*media.Item {
	items := make([]*media.Item, 0, len(metadata))
	for _, m := range metadata {
		if m.Type != "movie" {
			continue
		}
		item := mapItem(m, media.TypeMovie)
		items = append(items, &item)
	}
	return items
}

// mapEpisodes converts Plex metadata to media items (episodes).
func mapEpisodes(metadata []metadataItem) []*media.Item {
	items := make([]*media.Item, 0, len(metadata))
	for _, m := range metadata {
		if m.Type != "episode" {
			continue
		}
		item := mapItem(m, media.TypeEpisode)
		items = append(items, &item)
	}
	return items
}

// mapVideoItems converts Plex metadata to playable media items (movies and episodes).
func mapVideoItems(metadata []metadataItem) []*media.Item {
	items := make([]*media.Item, 0, len(metadata))
	for _, m := range metadata {
		switch m.Type {
		case "movie":
			item := mapItem(m, media.TypeMovie)
			items = append(items, &item)
		case "episode":
			item := mapItem(m, media.TypeEpisode)
			items = append(items, &item)
		}
	}
	return items
}

func mapItem(m metadataItem, kind media.Type) media.Item {
	item := media.Item{
		ID:            m.RatingKey,
		Title:         m.Title,
		SortTitle:     m.TitleSort,
		LibraryID:     strconv.Itoa(m.LibrarySectionID),
		Summary:       m.Summary,
		Year:          m.Year,
		AddedAt:       m.AddedAt,
		UpdatedAt:     m.UpdatedAt,
		Duration:      time.Duration(m.Duration) * time.Millisecond,
		ViewOffset:    time.Duration(m.ViewOffset) * time.Millisecond,
		IsPlayed:      m.ViewCount > 0,
		Type:          kind,
		ContentRating: normalize.ContentRating(m.ContentRating),
	}
	if kind == media.TypeEpisode {
		item.ShowTitle = m.GrandparentTitle
		item.ShowID = m.GrandparentRatingKey
		item.SeasonNum = m.ParentIndex
		item.EpisodeNum = m.Index
		item.ParentID = m.ParentRatingKey
	}
	if item.SortTitle == "" {
		item.SortTitle = item.Title
	}
	if m.AudienceRating > 0 {
		item.Rating = m.AudienceRating
	} else if m.Rating > 0 {
		item.Rating = m.Rating
	}
	if len(m.Media) > 0 {
		version := m.Media[0]
		item.Bitrate = version.Bitrate
		item.Width = version.Width
		item.Height = version.Height
		item.VideoCodec = normalize.VideoCodec(version.VideoCodec)
		item.AudioCodec = normalize.AudioCodec(version.AudioCodec)
		item.AudioChannels = version.AudioChannels
		item.Container = normalize.Container(version.Container)
		if len(version.Part) > 0 {
			item.FileSize = version.Part[0].Size
		}
	}
	return item
}

// mapShows converts Plex metadata to media shows.
func mapShows(metadata []metadataItem) []*media.Show {
	shows := make([]*media.Show, 0, len(metadata))
	for _, m := range metadata {
		if m.Type != "show" {
			continue
		}
		show := media.Show{
			ID:             m.RatingKey,
			Title:          m.Title,
			SortTitle:      m.TitleSort,
			LibraryID:      strconv.Itoa(m.LibrarySectionID),
			Summary:        m.Summary,
			Year:           m.Year,
			AddedAt:        m.AddedAt,
			UpdatedAt:      m.UpdatedAt,
			SeasonCount:    m.ChildCount,
			EpisodeCount:   m.LeafCount,
			UnwatchedCount: m.LeafCount - m.ViewedLeafCount,
			ContentRating:  normalize.ContentRating(m.ContentRating),
		}
		if show.SortTitle == "" {
			show.SortTitle = show.Title
		}
		if m.AudienceRating > 0 {
			show.Rating = m.AudienceRating
		} else if m.Rating > 0 {
			show.Rating = m.Rating
		}
		shows = append(shows, &show)
	}
	return shows
}

// mapSeasons converts Plex metadata to media seasons.
func mapSeasons(metadata []metadataItem) []*media.Season {
	seasons := make([]*media.Season, 0, len(metadata))
	for _, m := range metadata {
		if m.Type != "season" {
			continue
		}
		season := media.Season{
			ID:             m.RatingKey,
			ShowID:         m.ParentRatingKey,
			ShowTitle:      m.ParentTitle,
			SeasonNum:      m.Index,
			Title:          m.Title,
			EpisodeCount:   m.LeafCount,
			UnwatchedCount: m.LeafCount - m.ViewedLeafCount,
		}
		seasons = append(seasons, &season)
	}
	return seasons
}

// mapPlaylists converts Plex metadata to media playlists.
func mapPlaylists(metadata []metadataItem) []*media.Playlist {
	playlists := make([]*media.Playlist, 0, len(metadata))
	for _, m := range metadata {
		if m.Type != "playlist" {
			continue
		}
		playlist := media.Playlist{
			ID:        m.RatingKey,
			Title:     m.Title,
			ItemCount: m.LeafCount,
			Duration:  time.Duration(m.Duration) * time.Millisecond,
			UpdatedAt: m.UpdatedAt,
		}
		playlists = append(playlists, &playlist)
	}
	return playlists
}

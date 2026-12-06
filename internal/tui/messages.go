package tui

import (
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

// statesMsg carries collection states published by the catalog.
type statesMsg []catalog.State

// loadDoneMsg reports that a load request settled.
type loadDoneMsg struct {
	Request request
	Warning error // usable data could not be persisted
	Err     error
}

type actionMsg struct {
	Request         request
	Write           catalog.WriteResult
	SuccessText     string
	DeletedPlaylist string
	Item            media.Item
	Playback        bool
	Err             error
}

type playlistModalDataMsg struct {
	Request   request
	Playlists []*media.Playlist
	Contains  map[string]bool
	Item      media.Item
	Err       error
}

type tickMsg struct{}
type showLoadingMsg struct {
	Key     string
	Attempt uint64
}
type logoutCompleteMsg struct{ Error error }

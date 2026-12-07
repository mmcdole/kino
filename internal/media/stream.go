package media

import "time"

// Stream is what a player opens for one play of an item.
type Stream struct {
	PlayID string        // the server's play to report on; empty when the server keeps none
	URL    string        // stream or file URL to open
	Start  time.Duration // where to start playback
}

// PlayState is what the player is doing, as a progress report gives it.
type PlayState string

const (
	PlayPlaying PlayState = "playing"
	PlayPaused  PlayState = "paused"
	PlayEnded   PlayState = "ended"
)

// Progress is one report of where a play is.
type Progress struct {
	Position time.Duration
	State    PlayState
	// SeekToFirstFrame is, after a seek, how long the first frame took.
	SeekToFirstFrame time.Duration
}

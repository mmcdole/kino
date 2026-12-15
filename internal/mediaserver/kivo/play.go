package kivo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// playerCapabilities is what kino declares for the desktop players it
// launches, which play nearly anything. Dolby Vision is left out: how a
// DV-only stream looks depends on the player's video output, so the server
// decides. A file the player still can't open falls back to a transcode.
var playerCapabilities = capabilities{
	File: fileCapabilities{Containers: []string{"mkv", "mp4", "webm", "avi", "ts", "mov"}},
	Video: []videoCapability{
		{Codec: "h264", Delivery: []string{"file", "stream"}, MaxBitDepth: 10},
		{Codec: "hevc", Delivery: []string{"file", "stream"}, MaxBitDepth: 10, HDR: []string{"hdr10", "hlg"}},
		{Codec: "av1", Delivery: []string{"file", "stream"}, MaxBitDepth: 10, HDR: []string{"hdr10", "hlg"}},
		{Codec: "vp9", Delivery: []string{"file", "stream"}, MaxBitDepth: 10},
	},
	Audio: []audioCapability{
		{Codec: "aac", Delivery: []string{"file", "stream"}, MaxChannels: 8},
		{Codec: "ac3", Delivery: []string{"file", "stream"}, MaxChannels: 8},
		{Codec: "eac3", Delivery: []string{"file", "stream"}, MaxChannels: 8},
		{Codec: "opus", Delivery: []string{"file", "stream"}, MaxChannels: 8},
		{Codec: "flac", Delivery: []string{"file", "stream"}, MaxChannels: 8},
		{Codec: "mp3", Delivery: []string{"file", "stream"}, MaxChannels: 2},
		{Codec: "truehd", Delivery: []string{"file", "stream"}, MaxChannels: 8},
		{Codec: "dts", Delivery: []string{"file", "stream"}, MaxChannels: 8},
	},
	Subtitles: []subtitleCapability{
		{Codec: "webvtt", Delivery: []string{"file", "stream"}},
		{Codec: "subrip", Delivery: []string{"file"}},
		{Codec: "ass", Delivery: []string{"file"}},
		{Codec: "mov_text", Delivery: []string{"file"}},
		{Codec: "hdmv_pgs_subtitle", Delivery: []string{"file"}},
		{Codec: "dvd_subtitle", Delivery: []string{"file"}},
	},
}

var fileOnlyCapabilities = buildFileOnlyCapabilities(playerCapabilities)

func buildFileOnlyCapabilities(src capabilities) capabilities {
	caps := src
	caps.Video = append([]videoCapability(nil), src.Video...)
	for i := range caps.Video {
		caps.Video[i].Delivery = []string{"file"}
	}
	caps.Audio = append([]audioCapability(nil), src.Audio...)
	for i := range caps.Audio {
		caps.Audio[i].Delivery = []string{"file"}
	}
	caps.Subtitles = append([]subtitleCapability(nil), src.Subtitles...)
	for i := range caps.Subtitles {
		caps.Subtitles[i].Delivery = []string{"file"}
	}
	return caps
}

// StartPlay starts a play of a work at a position on its timeline. Without
// hls the server sends only files: a work that needs a transcode is refused.
func (c *Client) StartPlay(ctx context.Context, itemID string, at time.Duration, hls bool) (media.Stream, error) {
	caps := playerCapabilities
	if !hls {
		caps = fileOnlyCapabilities
	}
	// Kino makes no explicit track choices. Omit saveForSeries so playback
	// never changes the viewer's saved audio or subtitle preferences.
	req := playCreate{WorkID: itemID, PositionMs: at.Milliseconds(), Capabilities: caps}
	var resp playStarted
	if err := c.send(ctx, http.MethodPost, "/plays", req, &resp); err != nil {
		return media.Stream{}, err
	}
	return c.stream(resp), nil
}

// ReportPlay is the heartbeat. A play the server no longer has is
// media.ErrItemNotFound.
func (c *Client) ReportPlay(ctx context.Context, playID string, p media.Progress) error {
	req := playHeartbeat{PositionMs: p.Position.Milliseconds(), State: string(p.State), SeekToFirstFrameMs: p.SeekToFirstFrame.Milliseconds()}
	return c.send(ctx, http.MethodPatch, "/plays/"+url.PathEscape(playID), req, nil)
}

// StopPlay saves the position and ends the play.
func (c *Client) StopPlay(ctx context.Context, playID string, at time.Duration) error {
	return c.send(ctx, http.MethodPost, "/plays/"+url.PathEscape(playID)+"/stop", playStop{PositionMs: at.Milliseconds()}, nil)
}

// FallbackPlay ends a play the player couldn't open and starts one at the
// same position that transcodes everything.
func (c *Client) FallbackPlay(ctx context.Context, playID string, at time.Duration, detail string) (media.Stream, error) {
	if len(detail) > 1000 {
		detail = detail[:1000]
	}
	req := playFallbackRequest{PositionMs: at.Milliseconds(), Code: "mediaSourceError", Detail: detail}
	var resp playStarted
	if err := c.send(ctx, http.MethodPost, "/plays/"+url.PathEscape(playID)+"/fallback", req, &resp); err != nil {
		return media.Stream{}, err
	}
	return c.stream(resp), nil
}

// stream resolves a play's media URL, which is relative to /api/v1/.
func (c *Client) stream(p playStarted) media.Stream {
	rel := p.URL
	if p.Delivery == "file" && len(p.Parts) > 0 {
		rel = p.Parts[0].URL
	}
	u := ""
	if rel != "" {
		u = c.baseURL + apiPrefix + "/" + strings.TrimPrefix(rel, "/")
	}
	return media.Stream{PlayID: p.ID, URL: u, Start: millis(p.StartMs)}
}

// problemError turns the problem documents a user can act on into errors
// worded for them; anything else is returned as it is.
func problemError(err error) error {
	p, ok := decodeProblem(err)
	if !ok {
		return err
	}
	switch p.Code {
	case "streamLimit":
		var where []string
		for _, pl := range p.Plays {
			if pl.ClientName != "" {
				where = append(where, fmt.Sprintf("%s (%s)", pl.ClientName, pl.Title))
			} else {
				where = append(where, pl.Title)
			}
		}
		if len(where) == 0 {
			return &media.RefusedError{Message: "Your stream limit is reached. Stop a play elsewhere to play here."}
		}
		return &media.RefusedError{Message: "Already playing on " + strings.Join(where, " and ") + ". Stop one to play here."}
	case "transcodeBusy":
		if p.Reason == "storageFull" {
			return &media.RefusedError{Message: "The server's transcode disk is full."}
		}
		return &media.RefusedError{Message: "The server is busy transcoding. Try again in a minute."}
	case "notPlayable":
		return &media.RefusedError{Message: "Can't play this here: " + reasonText(p.Reason) + "."}
	case "noFallback":
		return media.ErrNoFallback
	case "nameTaken":
		return errors.New("a list with that name already exists")
	case "conflict":
		if p.Detail != "" {
			return errors.New(p.Detail)
		}
	}
	return err
}

// reasonText words a PlaybackReason for a notPlayable refusal.
func reasonText(reason string) string {
	switch reason {
	case "sourceUnreadable":
		return "the server can't read the file"
	case "transcodeFailed":
		return "the server failed to transcode it"
	case "keyframeIndexMissing":
		return "the server hasn't indexed the file yet"
	case "noTracks":
		return "it has nothing to play"
	case "fileUnplayable":
		return "its format can't be played or converted"
	case "subtitleUnplayable":
		return "its subtitles can't be played or converted"
	case "subtitlesUnavailable":
		return "the server couldn't prepare its subtitles"
	case "planUnreadable":
		return "the server couldn't read its playback plan"
	case "downloadsNotAllowed":
		return "downloads aren't allowed for this account"
	case "":
		return "the server gave no reason"
	default:
		return reason
	}
}

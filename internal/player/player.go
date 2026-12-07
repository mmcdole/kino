package player

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

// Starter is the backend operation playback consumes. A backend whose plays
// need reporting also implements Tracker. hls says whether the player can
// open an HLS stream.
type Starter interface {
	StartPlay(ctx context.Context, itemID string, at time.Duration, hls bool) (media.Stream, error)
}

// SessionCommand is the hidden kino subcommand that runs a play session.
const SessionCommand = "play-session"

// readyWait is how long starting playback waits for the session to say the
// player is playing.
const readyWait = 10 * time.Second

// Player starts an item's play and opens it in an external player.
type Player struct {
	launcher *launcher
	starter  Starter
	logger   *slog.Logger
}

// New returns a Player that launches command with args, or detects an
// installed player when command is empty. seekFlag overrides the known
// resume flag for command (e.g. "--start=%d").
func New(command string, args []string, seekFlag string, starter Starter, logger *slog.Logger) *Player {
	if logger == nil {
		logger = slog.Default()
	}
	return &Player{
		launcher: newLauncher(command, args, seekFlag, logger),
		starter:  starter,
		logger:   logger,
	}
}

const startTimeout = 15 * time.Second

// Play starts playback of a media item from the beginning.
func (p *Player) Play(ctx context.Context, item media.Item) error {
	return p.playItem(ctx, item, 0)
}

// Resume starts playback from the saved position.
func (p *Player) Resume(ctx context.Context, item media.Item) error {
	return p.playItem(ctx, item, item.ViewOffset)
}

// StreamURLs starts a play for item and returns its part URLs without
// launching a player or reporting progress.
func (p *Player) StreamURLs(ctx context.Context, item media.Item, resume bool) ([]string, error) {
	var at time.Duration
	if resume {
		at = item.ViewOffset
	}
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	stream, err := p.starter.StartPlay(ctx, item.ID, at, true)
	if err != nil {
		return nil, err
	}
	if len(stream.Parts) == 0 {
		return nil, media.ErrItemNotFound
	}
	urls := make([]string, len(stream.Parts))
	for i, part := range stream.Parts {
		urls[i] = part.URL
	}
	return urls, nil
}

// playItem starts the play and launches the player. A play the server keeps
// is handed to a session process, which outlives kino as the player does.
func (p *Player) playItem(ctx context.Context, item media.Item, offset time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	stream, err := p.starter.StartPlay(ctx, item.ID, offset, p.launcher.playsHLS(ctx))
	if err != nil {
		p.logger.Error("failed to start play", "error", err, "itemID", item.ID)
		return err
	}
	if len(stream.Parts) == 0 {
		return media.ErrItemNotFound
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	p.logger.Info("launching playback", "title", item.Title, "itemID", item.ID, "offset", stream.Start, "tracked", stream.PlayID != "")

	if stream.PlayID == "" {
		return p.launcher.launch(ctx, stream.Parts[0].URL, stream.Start)
	}
	started, err := spawnSession(ctx, stream)
	if err != nil {
		// Only stop the play here if the session process never started; once
		// started, play-session owns StopPlay so a slow start or canceled wait
		// never kills a running player's server session.
		if !started {
			if tracker, ok := p.starter.(Tracker); ok {
				stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), trackerTimeout)
				defer stop()
				_ = tracker.StopPlay(stopCtx, stream.PlayID, stream.Start)
			}
		}
		return err
	}
	return nil
}

// spawnSession starts `kino play-session` with stream on its stdin and waits
// for it to report the play playing. started is true once the child process
// has been spawned.
func spawnSession(ctx context.Context, stream media.Stream) (started bool, err error) {
	exe, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("finding kino to run the play session: %w", err)
	}
	data, err := json.Marshal(stream)
	if err != nil {
		return false, err
	}
	cmd := exec.Command(exe, SessionCommand)
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("starting the play session: %w", err)
	}
	line := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(out).ReadString('\n')
		line <- strings.TrimSpace(l)
		// Wait after reading the pipe so Wait never closes out before ReadString completes.
		_ = cmd.Wait()
	}()
	// The session says once the player plays or failed to; past readyWait
	// (a slow transcode start) kino stops waiting, and the session carries
	// on. It is never killed: that would orphan a running player.
	select {
	case <-ctx.Done():
		return true, ctx.Err()
	case <-time.After(readyWait):
		return true, nil
	case l := <-line:
		return true, parseSessionStatus(l)
	}
}

func parseSessionStatus(line string) error {
	switch {
	case line == "ok":
		return nil
	case strings.HasPrefix(line, "auth-error "):
		return fmt.Errorf("%w: %s", media.ErrAuthFailed, strings.TrimPrefix(line, "auth-error "))
	case strings.HasPrefix(line, "error "):
		return errors.New(strings.TrimPrefix(line, "error "))
	default:
		return fmt.Errorf("the play session exited before the player started")
	}
}

// RunSession is the play-session subcommand: it reads a Stream from in,
// launches the player, writes "ok" or "error <message>" to out once the
// play is playing or has failed, and follows it until the player exits or
// ctx ends.
func (p *Player) RunSession(ctx context.Context, in io.Reader, out io.Writer) error {
	tracker, ok := p.starter.(Tracker)
	if !ok {
		fmt.Fprintln(out, "error this server keeps no plays")
		return errors.New("server keeps no plays")
	}
	var stream media.Stream
	if err := json.NewDecoder(in).Decode(&stream); err != nil || stream.PlayID == "" || len(stream.Parts) == 0 {
		fmt.Fprintln(out, "error no play to follow")
		return fmt.Errorf("reading the play: %v", err)
	}
	ready := func(err error) {
		if err != nil {
			prefix := "error "
			if errors.Is(err, media.ErrAuthFailed) {
				prefix = "auth-error "
			}
			fmt.Fprintln(out, prefix+strings.ReplaceAll(err.Error(), "\n", " "))
			return
		}
		fmt.Fprintln(out, "ok")
	}
	return newSession(tracker, p.launcher, p.logger).run(ctx, stream, ready)
}

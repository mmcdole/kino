package player

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

type trackedStarter struct {
	*fakeTracker
	start func(string, time.Duration, bool) media.Stream
}

func (s trackedStarter) StartPlay(_ context.Context, id string, at time.Duration, hls bool) (media.Stream, error) {
	return s.start(id, at, hls), nil
}

func (s trackedStarter) StopPlay(ctx context.Context, id string, at time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.fakeTracker.StopPlay(ctx, id, at)
}

func TestCancelBeforeSessionStopsTrackedPlay(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := trackedStarter{newFakeTracker(), func(string, time.Duration, bool) media.Stream {
		cancel()
		return media.Stream{PlayID: "p", URL: "https://example.invalid/movie", Start: time.Minute}
	}}
	p := New(Options{Command: "mpv"}, server, nil)
	if err := p.Play(ctx, media.Item{ID: "movie"}, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("Play returned %v, want cancellation", err)
	}
	if got := len(server.calls); got != 1 {
		t.Fatalf("got %d calls, want exactly one stop with a live context", got)
	}
	if c := <-server.calls; c.kind != "stop" || c.play != "p" || c.at != time.Minute {
		t.Fatalf("unexpected cleanup: %+v", c)
	}
}

func TestStreamURLLeavesPlayAvailable(t *testing.T) {
	server := trackedStarter{newFakeTracker(), func(id string, at time.Duration, hls bool) media.Stream {
		if id != "movie" || at != time.Minute || !hls {
			t.Fatalf("StartPlay(%q, %v, %v)", id, at, hls)
		}
		return media.Stream{PlayID: "p", URL: "https://example.invalid/movie"}
	}}
	p := New(Options{}, server, nil)
	url, err := p.StreamURL(t.Context(), "movie", time.Minute)
	if err != nil || url != "https://example.invalid/movie" || len(server.calls) != 0 {
		t.Fatalf("StreamURL returned %q, %v with %d tracker calls", url, err, len(server.calls))
	}
}

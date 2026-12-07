package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/mmcdole/kino/internal/config"
	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/mediaserver/jellyfin"
	"github.com/mmcdole/kino/internal/mediaserver/kivo"
	"github.com/mmcdole/kino/internal/mediaserver/plex"
)

func TestClientConstructionDoesNotRequireNetwork(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	cfg := &config.Config{}
	cfg.Server.Type = config.Plex
	cfg.Server.URL = srv.URL
	cfg.Server.Token = "token"
	if _, err := newServer(cfg, nil); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("client construction blocked startup on network I/O")
	}
}

// Exercise the public backend contract, including non-retried mutations:
// cancellation during a request must not be reported as an offline server.
func TestBackendCancellationAndNotFound(t *testing.T) {
	for _, backend := range []string{"plex", "jellyfin", "kivo"} {
		t.Run(backend, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("key") == "missing" ||
					r.URL.Path == "/Users/user/PlayedItems/missing" ||
					r.URL.Path == "/api/v1/works/missing/user-state" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				close(started)
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer func() {
				close(release)
				srv.Close()
			}()
			var client server
			switch backend {
			case "plex":
				client = plex.NewClient(srv.URL, "token", "device", nil)
			case "jellyfin":
				client = jellyfin.NewClient(srv.URL, "token", "user", "device", nil)
			case "kivo":
				client = kivo.NewClient(srv.URL, "token", nil)
			}
			if err := client.SetWatched(context.Background(), "missing", true); !errors.Is(err, media.ErrItemNotFound) {
				t.Fatalf("404: %v", err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- client.SetWatched(ctx, "item", true) }()
			<-started
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) || errors.Is(err, media.ErrServerOffline) {
				t.Fatalf("canceled request: %v", err)
			}
		})
	}
}

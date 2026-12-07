package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/config"
	"github.com/mmcdole/kino/internal/mediaserver/jellyfin"
	"github.com/mmcdole/kino/internal/mediaserver/kivo"
	"github.com/mmcdole/kino/internal/mediaserver/plex"
	"github.com/mmcdole/kino/internal/player"
)

// server is everything the application needs from a media server: catalog
// browsing and mutations, and starting plays. Some servers also have playlists
// (catalog.PlaylistBackend) or keep plays to report on (player.Tracker).
type server interface {
	catalog.Backend
	player.Starter
}

// newServer returns the client for the configured server type.
func newServer(cfg *config.Config, logger *slog.Logger) (server, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	if cfg.Server.URL == "" {
		return nil, fmt.Errorf("server URL is required")
	}
	if cfg.Server.Token == "" {
		return nil, fmt.Errorf("server token is required")
	}

	switch cfg.Server.Type {
	case config.Plex:
		return plex.NewClient(cfg.Server.URL, cfg.Server.Token, cfg.Server.DeviceID, logger), nil
	case config.Jellyfin:
		if cfg.Server.UserID == "" {
			return nil, fmt.Errorf("Jellyfin requires user ID")
		}
		return jellyfin.NewClient(cfg.Server.URL, cfg.Server.Token, cfg.Server.UserID, cfg.Server.DeviceID, logger), nil
	case config.Kivo:
		return kivo.NewClient(cfg.Server.URL, cfg.Server.Token, logger), nil
	default:
		return nil, fmt.Errorf("unknown server type: %s", cfg.Server.Type)
	}
}

const detectTimeout = 10 * time.Second

// detectServerType probes a server URL to determine if it's Kivo, Jellyfin or
// Plex.
func detectServerType(ctx context.Context, serverURL string) (config.ServerType, error) {
	client := &http.Client{Timeout: detectTimeout}

	// All three endpoints are unauthenticated. They go from the most specific
	// check to the least.
	kivoErr := kivo.Probe(ctx, client, serverURL)
	if kivoErr == nil {
		return config.Kivo, nil
	}
	jellyfinErr := jellyfin.Probe(ctx, client, serverURL)
	if jellyfinErr == nil {
		return config.Jellyfin, nil
	}
	plexErr := plex.Probe(ctx, client, serverURL)
	if plexErr == nil {
		return config.Plex, nil
	}
	return "", fmt.Errorf("could not detect server type: tried Kivo (%v), Jellyfin (%v), Plex (%v)", kivoErr, jellyfinErr, plexErr)
}

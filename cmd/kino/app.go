package main

import (
	"fmt"
	"log/slog"

	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/config"
	"github.com/mmcdole/kino/internal/player"
)

// app holds the catalog, player, and optional launcher command.
type app struct {
	catalog     *catalog.Catalog
	playback    *player.Player
	menuCommand []string
}

// newApp connects the configured server to the catalog and player.
func newApp(cfg *config.Config, logger *slog.Logger) (*app, error) {
	client, err := newServer(cfg.Server, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create media client: %w", err)
	}
	return &app{
		catalog:     catalog.New(client, catalog.CacheDir(cfg.Server.URL, cfg.Server.UserID)),
		playback:    player.New(playerOptions(cfg.Player), client, logger),
		menuCommand: cfg.Menu.Command,
	}, nil
}

// loadConfig installs the configured logger for the current command.
func loadConfig() (*config.Config, *slog.Logger, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load config: %w", err)
	}
	logger, err := openLogger(cfg.Logging)
	if err != nil {
		logger = slog.New(slog.DiscardHandler)
	}
	slog.SetDefault(logger)
	return cfg, logger, nil
}

func playerOptions(cfg config.PlayerConfig) player.Options {
	return player.Options{
		Command:  cfg.Command,
		Args:     cfg.Args,
		SeekFlag: cfg.StartFlag,
	}
}

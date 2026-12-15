// Command kino browses and plays media from Kivo, Plex, and Jellyfin servers.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/player"
	"github.com/mmcdole/kino/internal/tui"
)

// Version is set at build time via -ldflags.
var Version = "dev"

func main() {
	var showVersion bool
	flag.BoolVar(&showVersion, "v", false, "print version")
	flag.BoolVar(&showVersion, "version", false, "print version")
	flag.Parse()

	if showVersion {
		fmt.Printf("kino %s\n", Version)
		return
	}

	switch name := flag.Arg(0); name {
	case "menu", "play", "url", "pick":
		if err := runMenuCommand(name, flag.Args()[1:]); err != nil {
			reportMenuError(err)
			os.Exit(1)
		}
	case player.SessionCommand:
		if err := runPlaySession(); err != nil {
			slog.Error("play session failed", "error", err)
			os.Exit(1)
		}
	default:
		if err := runBrowser(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	}
}

func runBrowser() error {
	cfg, logger, err := loadConfig()
	if err != nil {
		return err
	}

	logger.Info("starting kino", "version", Version)

	if !cfg.IsConfigured() {
		if err := runSetup(cfg, logger); err != nil {
			return err
		}
	}

	path := cfg.ThemePath()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := tui.SetTheme(data); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	a, err := newApp(cfg, logger)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := tui.New(ctx, a.catalog, a.playback, tui.Options{
		ShowWatchStatus:   cfg.UI.ShowWatchStatus,
		ShowLibraryCounts: cfg.UI.ShowLibraryCounts,
		Logout:            cfg.ClearServer,
	})
	p := tea.NewProgram(model, tea.WithAltScreen())

	logger.Info("starting TUI")

	result, err := p.Run()
	if err != nil {
		logger.Error("TUI error", "error", err)
		return fmt.Errorf("TUI error: %w", err)
	}

	cancel()
	if final, ok := result.(*tui.Model); ok && final.LoggedOut() {
		if err := a.catalog.ClearCache(); err != nil {
			return err
		}
	}
	logger.Info("shutting down")
	return nil
}

// runPlaySession reads a stream from stdin and reports progress until the
// player exits. This child can outlive the browser or menu command that started it.
func runPlaySession() error {
	cfg, logger, err := loadConfig()
	if err != nil {
		fmt.Println("error " + strings.ReplaceAll(err.Error(), "\n", " "))
		return err
	}
	logger = logger.With("component", "play-session")

	client, err := newServer(cfg.Server, logger)
	if err != nil {
		fmt.Println("error " + strings.ReplaceAll(err.Error(), "\n", " "))
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	playback := player.New(playerOptions(cfg.Player), client, logger)
	return playback.RunSession(ctx, os.Stdin, os.Stdout)
}

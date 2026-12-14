package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/mmcdole/kino/internal/media"
	"github.com/mmcdole/kino/internal/menu"
)

// Launcher mode: kino lists the library for a dmenu-style launcher and plays,
// or prints the stream of, the line it returns.
//
//	kino menu | fuzzel --dmenu | kino play
//	kino pick            # the same, with a detected or configured launcher
//	kino pick --url      # print the stream URL instead of playing
const menuUsage = `Usage:
  kino menu [--refresh]          List movies and shows, one per line
  kino play [line]               Play the line (or stdin): a movie resumes,
                                 a show plays its next unwatched episode
  kino url [line]                Print the line's stream URL instead
  kino pick [--url] [--query text] [--refresh] [-- launcher argv...]
                                 Show the list in a launcher and play the pick;
                                 a show opens its episodes

The launcher is menu.command in the config, or the first found of:
vicinae dmenu, fuzzel --dmenu, rofi -dmenu, wofi --dmenu, dmenu.
`

// errDismissed is a launcher closed without a pick partway through.
var errDismissed = errors.New("dismissed")

func runMenuCommand(name string, args []string) error {
	fs := flag.NewFlagSet("kino "+name, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, menuUsage) }
	refresh := fs.Bool("refresh", false, "fetch the library from the server instead of the cache")
	asURL, query := false, ""
	if name == "pick" {
		fs.BoolVar(&asURL, "url", false, "print the stream URL instead of playing")
		fs.StringVar(&query, "query", "", "open the launcher with this search typed in")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	a, err := openMenuApp()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch name {
	case "menu":
		entries, err := a.menuEntries(ctx, *refresh)
		if err != nil {
			return err
		}
		return writeLabels(os.Stdout, entries)
	case "play", "url":
		line, err := lineArg(fs.Args())
		if err != nil {
			return err
		}
		return a.playMenuLine(ctx, line, name == "url", *refresh)
	default: // pick
		entries, err := a.menuEntries(ctx, *refresh)
		if err != nil {
			return err
		}
		argv := fs.Args()
		if len(argv) == 0 {
			argv = a.menuCommand
		}
		if len(argv) == 0 {
			if argv = detectLauncher(); argv == nil {
				return errors.New("no launcher found: install vicinae, fuzzel, rofi, wofi or dmenu, or set menu.command")
			}
		}
		line, err := runLauncher(ctx, withQuery(argv, query), entries)
		if err != nil || line == "" {
			return err // an empty pick is a dismissed launcher
		}
		err = a.playMenuEntry(ctx, entries, line, asURL, argv)
		if errors.Is(err, errDismissed) {
			return nil
		}
		return err
	}
}

// openMenuApp loads the config and opens the app for a command that can't run
// kino's interactive sign-in.
func openMenuApp() (*app, error) {
	cfg, logger, err := loadConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.IsConfigured() {
		return nil, fmt.Errorf("not signed in: run kino once to set up a server")
	}
	return newApp(cfg, logger)
}

// lineArg is the chosen line from the arguments, or else from stdin.
func lineArg(args []string) (string, error) {
	if len(args) > 0 {
		return strings.Join(args, " "), nil
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(data))
	if line == "" {
		return "", errors.New("nothing chosen: pass a line from 'kino menu' as an argument or on stdin")
	}
	return line, nil
}

func writeLabels(w io.Writer, entries []menu.Entry) error {
	var buf bytes.Buffer
	for _, e := range entries {
		buf.WriteString(e.Label)
		buf.WriteByte('\n')
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// menuEntries builds the menu from the cache, so a launcher opens at once.
// Only what was never cached, or everything with refresh, comes from the
// server; kino's own browsing keeps the cache current.
func (a *app) menuEntries(ctx context.Context, refresh bool) ([]menu.Entry, error) {
	libs, err := a.libraries(ctx, refresh)
	if err != nil {
		return nil, fmt.Errorf("loading libraries: %w", err)
	}
	var libraries []menu.Library
	for _, lib := range libs {
		items, err := a.libraryItems(ctx, lib, refresh)
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", lib.Name, err)
		}
		libraries = append(libraries, menu.Library{Library: lib, Items: items})
	}
	return menu.Entries(libraries), nil
}

func (a *app) libraries(ctx context.Context, refresh bool) ([]media.Library, error) {
	if !refresh {
		if libs, ok := a.catalog.CachedLibraries(); ok {
			return libs, nil
		}
	}
	return a.catalog.Libraries(ctx, refresh)
}

func (a *app) libraryItems(ctx context.Context, lib media.Library, refresh bool) ([]media.ListItem, error) {
	if !refresh {
		if items, ok := a.catalog.CachedLibraryItems(lib.ID); ok {
			return items, nil
		}
	}
	return a.catalog.LibraryItems(ctx, lib, refresh)
}

func (a *app) playMenuLine(ctx context.Context, line string, asURL, refresh bool) error {
	entries, err := a.menuEntries(ctx, refresh)
	if err != nil {
		return err
	}
	return a.playMenuEntry(ctx, entries, line, asURL, nil)
}

// playMenuEntry resolves a label and plays the item or prints its stream URL.
func (a *app) playMenuEntry(ctx context.Context, entries []menu.Entry, line string, asURL bool, launcher []string) error {
	entry, ok := menu.Find(entries, line)
	if !ok {
		return fmt.Errorf("%q isn't in the library list; pass a line exactly as 'kino menu' prints it", strings.TrimSpace(line))
	}
	item, err := a.resolveMenuItem(ctx, entry, launcher)
	if err != nil {
		return err
	}
	at := item.ResumePosition()
	if asURL {
		url, err := a.playback.StreamURL(ctx, item.ID, at)
		if err != nil {
			return err
		}
		fmt.Println(url)
		return nil
	}
	return a.playback.Play(ctx, *item, at)
}

// resolveMenuItem refreshes movie progress or picks an episode for a show.
func (a *app) resolveMenuItem(ctx context.Context, entry menu.Entry, launcher []string) (*media.Item, error) {
	switch v := entry.Item.(type) {
	case *media.Item:
		// The menu came from the cache; the resume point must not. A fetch
		// trusts a library fetched in the last few minutes and otherwise
		// fetches it again.
		items, err := a.catalog.LibraryItems(ctx, entry.Library, false)
		if err == nil {
			for _, item := range items {
				if fresh, ok := item.(*media.Item); ok && fresh.ID == v.ID {
					return fresh, nil
				}
			}
		}
		return v, nil
	case *media.Show:
		episodes, err := a.loadEpisodes(ctx, v)
		if err != nil {
			return nil, err
		}
		if launcher == nil {
			ep, ok := menu.NextEpisode(episodes)
			if !ok {
				return nil, fmt.Errorf("%s has no episodes", v.Title)
			}
			return ep, nil
		}
		entries := menu.Episodes(episodes)
		if len(entries) == 0 {
			return nil, fmt.Errorf("%s has no episodes", v.Title)
		}
		line, err := runLauncher(ctx, withPrompt(launcher, v.Title), entries)
		if err != nil {
			return nil, err
		}
		if line == "" {
			return nil, errDismissed
		}
		picked, ok := menu.Find(entries, line)
		if !ok {
			return nil, fmt.Errorf("%q isn't an episode of %s", line, v.Title)
		}
		return picked.Item.(*media.Item), nil
	default:
		return nil, fmt.Errorf("can't play %s", entry.Label)
	}
}

// loadEpisodes fetches a show's episodes across all seasons with current watch state.
func (a *app) loadEpisodes(ctx context.Context, show *media.Show) ([]*media.Item, error) {
	seasons, err := a.catalog.Seasons(ctx, show.ID, true)
	if err != nil {
		return nil, fmt.Errorf("loading %s's seasons: %w", show.Title, err)
	}
	var episodes []*media.Item
	for _, season := range seasons {
		eps, err := a.catalog.Episodes(ctx, season.ID, true)
		if err != nil {
			return nil, fmt.Errorf("loading %s %s: %w", show.Title, season.Title, err)
		}
		episodes = append(episodes, eps...)
	}
	return episodes, nil
}

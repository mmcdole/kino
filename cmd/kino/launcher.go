package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mmcdole/kino/internal/menu"
)

// launchers are tried in order when menu.command isn't set.
var launchers = [][]string{
	{"vicinae", "dmenu", "--navigation-title", "Kino", "--placeholder", "Search", "--no-quick-look"},
	{"fuzzel", "--dmenu", "--prompt", "kino> "},
	{"rofi", "-dmenu", "-i", "-p", "kino"},
	{"wofi", "--dmenu", "-i", "-p", "kino"},
	{"dmenu", "-i", "-p", "kino"},
}

// queryFlags are the flags known launchers take to start with a search
// typed in; a launcher without one opens with an empty search.
var queryFlags = map[string]string{
	"vicinae": "--query",
	"fuzzel":  "--search",
	"rofi":    "-filter",
	"wofi":    "--search",
}

func detectLauncher() []string {
	for _, argv := range launchers {
		if _, err := exec.LookPath(argv[0]); err == nil {
			return argv
		}
	}
	return nil
}

// withQuery adds query to argv as the launcher's initial search.
func withQuery(argv []string, query string) []string {
	if query == "" || len(argv) == 0 {
		return argv
	}
	flag, ok := queryFlags[filepath.Base(argv[0])]
	if !ok {
		return argv
	}
	return append(slices.Clone(argv), flag, query)
}

// withPrompt titles a second launcher list: it replaces the value of the
// launcher's title or prompt flag, when argv has one.
func withPrompt(argv []string, title string) []string {
	out := slices.Clone(argv)
	for i := 0; i+1 < len(out); i++ {
		switch out[i] {
		case "--navigation-title", "-n":
			out[i+1] = title
		case "--prompt", "-p":
			out[i+1] = title + "> "
		}
	}
	return out
}

// runLauncher feeds the labels to the launcher and returns the line picked,
// or "" when it was dismissed (launchers exit non-zero with no output).
func runLauncher(ctx context.Context, argv []string, entries []menu.Entry) (string, error) {
	var in, out, errOut bytes.Buffer
	if err := writeLabels(&in, entries); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = &in, &out, &errOut
	err := cmd.Run()
	line := strings.TrimSpace(out.String())
	if line != "" {
		return strings.SplitN(line, "\n", 2)[0], nil
	}
	var exit *exec.ExitError
	if err == nil || errors.As(err, &exit) && strings.TrimSpace(errOut.String()) == "" {
		return "", nil
	}
	if msg := strings.TrimSpace(errOut.String()); msg != "" {
		return "", fmt.Errorf("%s: %s", argv[0], msg)
	}
	return "", fmt.Errorf("running %s: %w", argv[0], err)
}

// reportMenuError shows a launcher-mode error where its user will see it: a
// launcher's commands have no terminal, so off one it is a notification too.
func reportMenuError(err error) {
	fmt.Fprintf(os.Stderr, "kino: %v\n", err)
	if info, statErr := os.Stderr.Stat(); statErr == nil && info.Mode()&os.ModeCharDevice != 0 {
		return
	}
	if path, lookErr := exec.LookPath("notify-send"); lookErr == nil {
		_ = exec.Command(path, "--app-name=kino", "kino", err.Error()).Run()
	}
}

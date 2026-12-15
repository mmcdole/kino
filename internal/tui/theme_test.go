package tui

import (
	"context"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/mmcdole/kino/internal/catalog"
	"github.com/mmcdole/kino/internal/media"
)

func TestThemeOverrides(t *testing.T) {
	original := theme
	t.Cleanup(func() { theme = original })
	if err := SetTheme([]byte(`borders: true
watched: "+"
in_progress: ">"
colors:
  accent: "#00BBDD"
  surface: "#333333"
`)); err != nil {
		t.Fatal(err)
	}
	m := New(context.Background(), catalog.New(&stubBackend{}, ""), &stubPlayback{}, Options{ShowWatchStatus: true})
	t.Cleanup(m.cancel)
	if !m.showBorders || theme.mutedColor != original.mutedColor {
		t.Fatal("expected borders and inherited muted color")
	}
	c := m.libraryColumn()
	if c.watchPart(media.WatchStatusInProgress).Text != ">" || c.watchPart(media.WatchStatusWatched).Text != "+" {
		t.Fatal("custom markers missing")
	}
	if theme.accentStyle.GetForeground() != lipgloss.Color("#00BBDD") || m.searchModal.input.PromptStyle.GetForeground() != theme.accentColor || theme.modalStyle.GetBackground() != lipgloss.Color("#333333") {
		t.Fatal("browser and modal styles out of sync")
	}
}

func TestInvalidTheme(t *testing.T) {
	for _, data := range []string{"bordres: true", "colors: {typo: red}", "colors: {accent: red}", "colors:\n  accent: #FFFFFF", "watched: 'xx'", "in_progress: '界'", "watched: ''", "watched: \"\\n\""} {
		if _, err := parseTheme([]byte(data)); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

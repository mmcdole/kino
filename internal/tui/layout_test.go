package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"
	"github.com/mmcdole/kino/internal/media"
	"github.com/muesli/termenv"
)

func TestLibraryWidthFollowsLabelsNotSelection(t *testing.T) {
	m, _ := summaryModel(t, &media.Show{Title: "Short"}, &media.Show{Title: strings.Repeat("Long", 30)})
	m.setLibraries([]media.Library{{ID: "a", Name: "TV"}, {ID: "b", Name: "Indian Movies"}})
	m.showInspector = true
	updateModel(m, tea.WindowSizeMsg{Width: 120, Height: 27})
	if m.layout.parentWidth != 19 || !strings.Contains(m.View(), "Indian Movies") {
		t.Fatalf("libraries should fit the longest name: %+v", m.layout)
	}
	before := m.layout
	m.topColumn().moveTo(1)
	m.libraryColumn().setFilter("TV")
	m.updateLayout()
	if m.layout != before {
		t.Fatalf("columns shifted from %+v to %+v", before, m.layout)
	}
	m.libraryColumn().clearFilter()
	m.libraryColumn().showLibraryCounts = true
	m.statusFor("b").finishSync(1234, nil)
	m.reconcileNavigation()
	if !strings.Contains(m.View(), "Indian Movies (1234)") {
		t.Fatalf("count did not fit after refresh: %+v", m.layout)
	}
}

func TestColumnLayoutFitsWindow(t *testing.T) {
	m, _ := summaryModel(t, &media.Show{Title: "A show"})
	m.topColumn().kind = colLibrary
	m.setLibraries([]media.Library{{ID: "a", Name: strings.Repeat("界", 50)}})
	seasons := newListColumn("A show", columnConfig{})
	seasons.kind = colSeasons
	seasons.replaceItems([]media.ListItem{&media.Season{SeasonNum: 1}})
	episodes := newListColumn("Season 1", columnConfig{})
	episodes.kind = colEpisodes
	episodes.replaceItems([]media.ListItem{&media.Item{Title: "Pilot", Type: media.TypeEpisode}})
	stack := append(m.columns, seasons, episodes)
	for depth := 1; depth <= len(stack); depth++ {
		m.columns = stack[:depth]
		for _, inspect := range []bool{false, true} {
			m.showInspector = inspect
			for _, width := range []int{32, 40, 41, 47, 48, 55, 56, 62, 63, 64, 80, 120, 200, 80} {
				updateModel(m, tea.WindowSizeMsg{Width: width, Height: 25})
				l := m.layout
				if w, h := lipgloss.Size(m.View()); w != width || h != 25 || l.activeWidth < minActiveWidth {
					t.Fatalf("depth %d inspector %t at %d: got %dx%d, %+v", depth, inspect, width, w, h, l)
				}
				if (l.inspectorWidth > 0) != (inspect && width >= 48) {
					t.Fatalf("inspector visibility at %d: %+v", width, l)
				}
				if depth == 4 && width == 120 && l.parentWidth != 15 {
					t.Fatalf("season column should fit Season 1: %+v", l)
				}
			}
		}
	}
}

func TestToggleBordersPreservesLayout(t *testing.T) {
	m, _ := summaryModel(t, &media.Show{Title: "Selected show", Summary: "Synopsis"})
	m.setLibraries([]media.Library{{ID: "a", Name: "Indian Movies"}})
	m.showInspector = true
	updateModel(m, tea.WindowSizeMsg{Width: 100, Height: 25})
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")}
	plain := ansi.Strip(m.View())
	updateModel(m, toggle)
	framed := ansi.Strip(m.View())
	if !strings.Contains(framed, "│  Indian Movies  │") || !strings.Contains(framed, "│  Libraries") {
		t.Fatalf("expected aligned heading and balanced library margins:\n%s", framed)
	}

	if strings.ContainsAny(plain, "╭╮╰╯│─") {
		t.Fatalf("unexpected border:\n%s", plain)
	}
	if w, h := lipgloss.Size(plain); w != 100 || h != 25 {
		t.Fatalf("borderless size = %dx%d", w, h)
	}
	withoutFrame := strings.Map(func(r rune) rune {
		if strings.ContainsRune("╭╮╰╯│─", r) {
			return ' '
		}
		return r
	}, framed)
	if plain != withoutFrame {
		t.Fatalf("toggling borders moved content:\n%s\n%s", framed, plain)
	}
	updateModel(m, toggle)
	if ansi.Strip(m.View()) != plain {
		t.Fatal("restoring borderless view changed the view")
	}
}

func TestHelpLayout(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 104, Height: 30}, {Width: 80, Height: 24}, {Width: 40, Height: 24}, {Width: 32, Height: 12}} {
		m, _ := summaryModel(t, &media.Item{Title: "Arrival"})
		updateModel(m, size)
		key := func(r rune) { m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}) }
		key('?')
		var pages string
		for m.overlay == overlayHelp {
			if m.helpPage > 10 {
				t.Fatal("help did not close")
			}
			view := m.View()
			if w, h := lipgloss.Size(view); w != size.Width || h != size.Height {
				t.Fatalf("help at %+v rendered %dx%d", size, w, h)
			}
			pages += ansi.Strip(view)
			key(' ')
		}
		for _, label := range []string{"Navigation", "Search & view", "Actions", "General", "Quit from anywhere"} {
			if !strings.Contains(pages, label) {
				t.Fatalf("missing %q at %+v:\n%s", label, size, pages)
			}
		}
		if size.Width >= 80 {
			if m.helpPage != 0 {
				t.Fatal("wide help should fit on one page")
			}
			column := -1
			for _, line := range strings.Split(pages, "\n") {
				for _, label := range []string{"Actions", "General"} {
					if i := strings.Index(line, label); i >= 0 {
						x := lipgloss.Width(line[:i])
						if column >= 0 && x != column {
							t.Fatalf("misaligned help headings:\n%s", pages)
						}
						column = x
					}
				}
			}
		}
		key('?')
		if m.helpPage != 0 {
			t.Fatal("help reopened on a later page")
		}
		m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEsc})
		if m.overlay != overlayNone {
			t.Fatal("escape did not close help")
		}
	}
}

func TestHelpBackground(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	for _, width := range []int{104, 40} {
		m := Model{width: width, height: 30}
		view := m.renderHelp()
		w, h := lipgloss.Size(view)
		buf := cellbuf.NewBuffer(w, h)
		cellbuf.SetContent(buf, view)
		want := buf.Cell(0, 0).Style.Bg
		for y := range h {
			for x := range w {
				if bg := buf.Cell(x, y).Style.Bg; bg == nil || bg != want {
					t.Fatalf("help at width %d: background at (%d,%d) = %v, want %v", width, x, y, bg, want)
				}
			}
		}
	}
}

func TestBrowserFooterAlignment(t *testing.T) {
	m, _ := summaryModel(t, &media.Item{
		Title: "Firestarter", Year: 2022, Rating: 5.4,
		Summary: strings.Repeat("A long synopsis that continues across many lines. ", 30),
	})
	m.topColumn().kind = colLibrary
	m.topColumn().title = "Movies"
	m.showInspector = true
	updateModel(m, tea.WindowSizeMsg{Width: 104, Height: 29})
	lines := strings.Split(ansi.Strip(m.View()), "\n")

	footer := lines[len(lines)-1]
	if !strings.HasPrefix(footer, "   Enter play   Space playlists") || !strings.HasSuffix(footer, "? help") || strings.Index(lines[1], "Libraries") != strings.Index(footer, "Enter") {
		t.Fatalf("footer misaligned: %q", footer)
	}
	if !strings.HasSuffix(strings.TrimSpace(lines[len(lines)-4]), "…") || strings.TrimSpace(lines[len(lines)-3]) != "" {
		t.Fatal("expected a clear line below the truncated synopsis")
	}
}

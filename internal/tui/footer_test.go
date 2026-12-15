package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mmcdole/kino/internal/media"
)

func TestFooterAndHelpShareActions(t *testing.T) {
	m, _ := summaryModel(t, &media.Item{Title: "Pilot", ViewOffset: time.Minute})
	c := m.topColumn()
	c.kind = colEpisodes
	check := func(want, absent string) {
		t.Helper()
		for _, view := range []string{m.renderFooter(), m.renderHelp()} {
			text := strings.ToLower(strings.Join(strings.Fields(ansi.Strip(view)), " "))
			if !strings.Contains(text, want) || strings.Contains(text, absent) {
				t.Fatalf("want %q without %q in %q", want, absent, text)
			}
		}
	}
	check("enter resume", "delete playlist")
	c.replaceItems([]media.ListItem{&media.Show{Title: "TV"}})
	check("enter open", "space playlists")
	c.kind = colPlaylists
	c.replaceItems([]media.ListItem{&media.Playlist{Title: "Watchlist", BuiltIn: true}})
	check("n new playlist", "delete playlist")
	c.replaceItems([]media.ListItem{&media.Playlist{Title: "Custom"}})
	check("x delete playlist", "mark watched")
	c.toggleFilter()
	if got := ansi.Strip(m.renderFooter()); !strings.Contains(got, "Enter apply   Esc cancel") || strings.Contains(got, "? help") {
		t.Fatal(got)
	}
	m.footer.show(noticeAlert, "Check account")
	m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEsc})
	if m.footer.notice.Text != "" || !c.isFilterTyping() {
		t.Fatal("Esc did not dismiss the alert before editing the filter")
	}
	m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyEnter})
	check("esc clear filter", "mark watched")
}

func TestFooterPriorityAndWidth(t *testing.T) {
	var f footer
	ctx := footerContext{actions: []shortcut{{"Enter", "Play"}, {"Space", "Playlists"}}, pending: 1, syncing: 2}
	before := ansi.Strip(f.view(120, ctx))
	if !strings.HasPrefix(before, "   Enter play   Space playlists") || !strings.Contains(before, "1 pending") || !strings.Contains(before, "2 syncing") {
		t.Fatal(before)
	}
	f.show(noticeError, "Offline")
	if f.show(noticeSuccess, "Updated") != nil {
		t.Fatal("success displaced an error")
	}
	if got := ansi.Strip(f.view(120, ctx)); !strings.HasPrefix(got, "   Offline") || strings.Contains(got, "Enter") {
		t.Fatal(got)
	}
	f.expire(f.seq)
	if got := ansi.Strip(f.view(120, ctx)); got != before {
		t.Fatal("hints did not return after expiry")
	}
	for _, kind := range []noticeKind{noticeInfo, noticeError, noticeAlert} {
		f.show(kind, "An error\n"+strings.Repeat("界", 70))
		for width := 1; width <= 130; width++ {
			line := f.view(width, ctx)
			if w, h := lipgloss.Size(line); w != width || h != 1 {
				t.Fatalf("width %d rendered %dx%d: %q", width, w, h, line)
			}
		}
	}
}

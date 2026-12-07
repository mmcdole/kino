package tui

import (
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestLogoutCallbackAndFailureReporting(t *testing.T) {
	m := testModel(t)
	m.logout = func() error { return errors.New("read-only config") }
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	cmd := m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	m = updateModel(m, cmd())
	if m.LoggedOut || m.loggingOut || m.notice.Kind != noticeError {
		t.Fatalf("failed logout was not reported: %+v", m.notice)
	}

	m.logout = func() error { return nil }
	m = updateModel(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	cmd = m.handleKeyMsg(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	m = updateModel(m, cmd())
	if !m.LoggedOut {
		t.Fatal("successful logout did not end the session")
	}
}

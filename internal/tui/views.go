package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mmcdole/kino/internal/catalog"
)

// renderSpinner renders a loading spinner
func renderSpinner(frame int) string {
	return spinnerStyle.Render(spinnerFrames[frame%len(spinnerFrames)])
}

// View renders the application
func (m *Model) View() string {
	if !m.ready {
		return "Loading..."
	}

	// Full-screen overlays replace the columns entirely
	switch m.overlay {
	case overlayHelp:
		return m.renderHelp()
	case overlayConfirmLogout:
		return m.renderLogoutConfirmation()
	case overlayConfirmDelete:
		return m.renderDeletePlaylistConfirmation()
	}

	stackLen := len(m.columns)
	layout := m.calculateColumnLayout(m.width)

	var content string

	if stackLen == 0 {
		content = ""
	} else {
		topIdx := stackLen - 1
		currentCol := m.columns[topIdx]

		// Build columns list based on what's visible
		var columnViews []string

		// Add grandparent column if visible (3+ columns, inspector hidden)
		if layout.grandparentWidth > 0 {
			columnViews = append(columnViews, m.columns[topIdx-2].View(false))
		}

		// Add parent column if visible (2+ columns)
		if layout.parentWidth > 0 {
			columnViews = append(columnViews, m.columns[topIdx-1].View(false))
		}

		// Active column is always visible
		columnViews = append(columnViews, currentCol.View(true))

		// Add inspector if visible
		if layout.inspectorWidth > 0 {
			columnViews = append(columnViews, m.inspector.View())
		}

		content = lipgloss.JoinHorizontal(lipgloss.Top, columnViews...)
	}

	// Footer
	footer := m.renderFooter()

	// Combine all
	view := lipgloss.JoinVertical(
		lipgloss.Left,
		content,
		footer,
	)

	// Modal overlays are centered over the columns
	var modal string
	switch m.overlay {
	case overlaySearch:
		modal = m.globalSearch.View()
	case overlaySort:
		modal = m.sortModal.View()
	case overlayPlaylists:
		modal = m.playlistModal.View()
	case overlayInput:
		modal = m.inputModal.View()
	}
	if modal != "" {
		view = lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal)
	}

	return view
}

// renderFooter renders a single-line minimal footer.
//
// Feedback scopes (see docs/architecture.md and notice.go):
//   - Row-scoped work (library sync) renders on the row; the footer only
//     carries a compact activity segment on the right, never full-width text.
//   - Column-scoped work (loads, refreshes, failures) renders in the column.
//   - The footer's left side is exclusively the notification slot: transient
//     events and persistent alerts.
func (m *Model) renderFooter() string {
	// Left side: current notification, styled by kind
	var left string
	if m.notice.Text != "" {
		switch m.notice.Kind {
		case noticeAlert:
			left = alertStyle.Render(m.notice.Text) + dimStyle.Render("  esc to dismiss")
		case noticeError:
			left = errorStyle.Render(m.notice.Text)
		case noticeSuccess:
			left = successStyle.Render(m.notice.Text)
		default:
			left = dimStyle.Render(m.notice.Text)
		}
	}

	// Center section: context-specific hints based on column type
	var center string
	if r, ok := m.topResource(); ok {
		switch r.Kind {
		case catalog.Playlists:
			center = accentStyle.Render("x") + dimStyle.Render(" Delete")
		case catalog.PlaylistItems:
			center = accentStyle.Render("x") + dimStyle.Render(" Remove")
		}
	}

	// Right side: compact background-sync segment + "? help" hint
	right := accentStyle.Render("?") + dimStyle.Render(" help")
	if n := m.activeSyncCount(); n > 0 {
		right = renderSpinner(m.spinnerFrame) + dimStyle.Render(fmt.Sprintf(" %d syncing", n)) + "   " + right
	}

	if pending := m.pendingActions(); pending > 0 {
		right = renderSpinner(m.spinnerFrame) + dimStyle.Render(fmt.Sprintf(" %d pending", pending)) + "   " + right
	}

	// Layout: left + centered hints + right
	leftWidth := lipgloss.Width(left)
	centerWidth := lipgloss.Width(center)
	rightWidth := lipgloss.Width(right)

	totalContent := leftWidth + centerWidth + rightWidth
	if totalContent >= m.width {
		// Not enough space - just left + right
		gap := max(0, m.width-leftWidth-rightWidth)
		return left + strings.Repeat(" ", gap) + right
	}

	// Center the hints in available space
	available := m.width - leftWidth - rightWidth
	leftPad := (available - centerWidth) / 2
	rightPad := available - centerWidth - leftPad

	return left + strings.Repeat(" ", leftPad) + center + strings.Repeat(" ", rightPad) + right
}

// renderHelp renders the help screen
func (m *Model) renderHelp() string {
	help := `
NAVIGATION                      PLAYBACK
  j/k        Up/down               Enter  Play/resume
  h/l        Back/drill in         p      Play from start
  Backspace  Back                  w      Mark watched
  g/Home     First item            u      Mark unwatched
  G/End      Last item
  PgUp/PgDn  Scroll page         PLAYLISTS
  Ctrl+u/d   Scroll half page      Space  Add/remove item
                                   n      New playlist
SEARCH & VIEW                      x      Delete / remove
  /          Filter              OTHER
  f          Global search         r      Refresh view
  s          Sort                  R      Refresh all
  i          Toggle inspector      q      Quit
                                   L      Logout
                                   Esc    Close / outcomeCancel

Press any key to return...
`

	return lipgloss.Place(m.width, m.height,
		lipgloss.Center, lipgloss.Center,
		modalStyle.Render(help))
}

// renderLogoutConfirmation renders the logout confirmation modal
func (m *Model) renderLogoutConfirmation() string {
	modal := `
              Log Out?

  This will clear your credentials,
  server URL, and all cached data.

        [Y] Yes      [N] No
`

	return lipgloss.Place(m.width, m.height,
		lipgloss.Center, lipgloss.Center,
		modalStyle.Render(modal))
}

// renderDeletePlaylistConfirmation renders the playlist delete confirmation
func (m *Model) renderDeletePlaylistConfirmation() string {
	name := truncate(m.confirmDelete.Title, 30)
	modal := fmt.Sprintf(`
        Delete Playlist?

  %q
  will be permanently deleted
  from the server.

      [Y] Yes      [N] No
`, name)

	return lipgloss.Place(m.width, m.height,
		lipgloss.Center, lipgloss.Center,
		modalStyle.Render(modal))
}

package tui

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

// renderSpinner renders a loading spinner
func renderSpinner(frame int) string {
	return theme.accentStyle.Render(spinnerFrames[frame%len(spinnerFrames)])
}

// View renders the application
func (m *Model) View() string {
	if !m.ready {
		return "Loading..."
	}

	if overlay := m.renderOverlay(); overlay != "" {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, overlay)
	}

	stackLen := len(m.columns)
	layout := m.layout

	var content string

	if stackLen > 0 {
		topIdx := stackLen - 1
		currentCol := m.columns[topIdx]

		// Build columns list based on what's visible
		var columnViews []string
		active, inactive := panelStyles(m.showBorders)

		// Add grandparent column if visible (3+ columns, inspector hidden)
		if layout.grandparentWidth > 0 {
			columnViews = append(columnViews, m.columns[topIdx-2].view(inactive))
		}

		// Add parent column if visible (2+ columns)
		if layout.parentWidth > 0 {
			columnViews = append(columnViews, m.columns[topIdx-1].view(inactive))
		}

		// Active column is always visible
		columnViews = append(columnViews, currentCol.view(active))

		// Add inspector if visible
		if layout.inspectorWidth > 0 {
			columnViews = append(columnViews, m.inspector.view(currentCol.selectedItem(), inactive))
		}

		content = lipgloss.JoinHorizontal(lipgloss.Top, columnViews...)
	}

	return lipgloss.JoinVertical(lipgloss.Left, content, m.renderFooter())
}

func (m *Model) renderOverlay() string {
	switch m.overlay {
	case overlayHelp:
		return m.renderHelp()
	case overlayConfirmLogout:
		return m.renderLogoutConfirmation()
	case overlayConfirmDelete:
		return m.renderDeletePlaylistConfirmation()
	case overlaySearch:
		return m.searchModal.view()
	case overlaySort:
		return m.sortModal.view()
	case overlayPlaylists:
		return m.playlistModal.view()
	case overlayInput:
		return m.inputModal.view()
	default:
		return ""
	}
}

// renderLogoutConfirmation renders the logout confirmation modal
func (m *Model) renderLogoutConfirmation() string {
	modal := `
              Log Out?

  This will clear your credentials,
  server URL, and all cached data.

        [Y] Yes      [N] No
`

	return theme.modalStyle.Render(modal)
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

	return theme.modalStyle.Render(modal)
}

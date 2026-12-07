package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

// summaryDelay is how long the selection must rest under an open inspector
// before its synopsis is asked for, so scrolling doesn't ask for every row.
const summaryDelay = 150 * time.Millisecond

type summaryDebounceMsg struct {
	seq uint64
	id  string
}

type summaryMsg struct {
	seq  uint64
	id   string
	text string
	err  error
}

func (m *Model) missingSummary(item media.ListItem) string {
	var id, text string
	switch v := item.(type) {
	case *media.Item:
		id, text = v.ID, v.Summary
	case *media.Show:
		id, text = v.ID, v.Summary
	default:
		return ""
	}
	if text != "" {
		return ""
	}
	if _, asked := m.summaries[id]; asked {
		return ""
	}
	return id
}

// withSummary returns item with its fetched synopsis, leaving the column's
// value alone.
func (m *Model) withSummary(item media.ListItem) media.ListItem {
	switch v := item.(type) {
	case *media.Item:
		if text := m.summaries[v.ID]; v.Summary == "" && text != "" {
			c := *v
			c.Summary = text
			return &c
		}
	case *media.Show:
		if text := m.summaries[v.ID]; v.Summary == "" && text != "" {
			c := *v
			c.Summary = text
			return &c
		}
	}
	return item
}

func (m *Model) wantSummary() tea.Cmd {
	id := ""
	if m.catalog.FetchesSummaries() && m.showInspector {
		if col := m.topColumn(); col != nil {
			id = m.missingSummary(col.selectedItem())
		}
	}
	if id == m.summaryWanted {
		return nil
	}
	m.summaryWanted = id
	m.summarySeq++
	if m.cancelSummary != nil {
		m.cancelSummary()
		m.cancelSummary = nil
	}
	if id == "" {
		return nil
	}
	seq := m.summarySeq
	return tea.Tick(summaryDelay, func(time.Time) tea.Msg { return summaryDebounceMsg{seq: seq, id: id} })
}

func (m *Model) startSummary(msg summaryDebounceMsg) tea.Cmd {
	if msg.seq != m.summarySeq || msg.id != m.summaryWanted {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelSummary = cancel
	cat := m.catalog
	return func() tea.Msg {
		text, err := cat.Summary(ctx, msg.id)
		return summaryMsg{seq: msg.seq, id: msg.id, text: text, err: err}
	}
}

func (m *Model) finishSummary(msg summaryMsg) {
	if msg.seq != m.summarySeq {
		return
	}
	if m.cancelSummary != nil {
		m.cancelSummary()
		m.cancelSummary = nil
	}
	if msg.err == nil {
		m.summaries[msg.id] = msg.text
	}
}

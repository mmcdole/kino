package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

func TestNotifySetsNoticeAndTimer(t *testing.T) {
	m := &Model{}

	cmd := m.notify(noticeInfo, "hello")
	if m.notice.Text != "hello" || m.notice.Kind != noticeInfo {
		t.Fatalf("notice not set: %+v", m.notice)
	}
	if cmd == nil {
		t.Fatal("transient notice must return an expiry timer")
	}

	if cmd := m.notify(noticeAlert, "act now"); cmd != nil {
		t.Fatal("alerts must not have expiry timers")
	}
}

// Notice expiry is scoped to the sequence that scheduled it.
func TestStaleTimerCannotClearNewerNotice(t *testing.T) {
	m := &Model{}

	m.notify(noticeInfo, "first")
	firstSeq := m.noticeSeq
	m.clearNotice()

	m.notify(noticeSuccess, "second")

	m.expireNotice(firstSeq) // first notice's timer fires late
	if m.notice.Text != "second" {
		t.Fatalf("stale timer cleared newer notice: %+v", m.notice)
	}

	m.expireNotice(m.noticeSeq) // the right timer clears it
	if m.notice.Text != "" {
		t.Fatalf("matching timer failed to clear: %+v", m.notice)
	}
}

func TestAlertOutranksTransientNotices(t *testing.T) {
	m := &Model{}

	m.notify(noticeAlert, "session expired")

	if cmd := m.notify(noticeSuccess, "Marked watched"); cmd != nil {
		t.Fatal("suppressed notice must not schedule a timer")
	}
	if m.notice.Text != "session expired" {
		t.Fatalf("transient notice displaced an alert: %+v", m.notice)
	}

	// Another alert may replace it
	m.notify(noticeAlert, "library gone")
	if m.notice.Text != "library gone" {
		t.Fatalf("alert failed to replace alert: %+v", m.notice)
	}

	// Explicit dismiss always works
	m.clearNotice()
	if m.notice.Text != "" {
		t.Fatal("clearNotice failed")
	}
}

func TestAllOperationErrorsUseAuthenticationAlert(t *testing.T) {
	for _, kind := range []string{"browse", "mutation", "playback", "modal"} {
		t.Run(kind, func(t *testing.T) {
			m := testModel(t)
			var msg tea.Msg
			switch kind {
			case "browse":
				m.libraryColumn().load.loadID = 1
				msg = librariesLoadedMsg{loadID: 1, err: media.ErrAuthFailed}
			case "modal":
				m.membershipSeq = 1
				msg = playlistMembershipsMsg{seq: 1, err: media.ErrAuthFailed}
			case "playback":
				msg = playbackMsg{pendingKey: "play:1", err: media.ErrAuthFailed}
			default:
				msg = watchedMsg{pendingKey: "watch:1", err: media.ErrAuthFailed}
			}
			m = updateModel(m, msg)
			if m.notice.Kind != noticeAlert || m.notice.Text != authFailedStatusMsg {
				t.Fatalf("%s bypassed error classification: %+v", kind, m.notice)
			}
		})
	}
}

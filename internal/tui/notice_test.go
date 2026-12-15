package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

func TestNotifySetsNoticeAndTimer(t *testing.T) {
	m := &Model{}

	cmd := m.footer.show(noticeInfo, "hello")
	if m.footer.notice.Text != "hello" || m.footer.notice.Kind != noticeInfo {
		t.Fatalf("notice not set: %+v", m.footer.notice)
	}
	if cmd == nil {
		t.Fatal("transient notice must return an expiry timer")
	}

	if cmd := m.footer.show(noticeAlert, "act now"); cmd != nil {
		t.Fatal("alerts must not have expiry timers")
	}
}

// Notice expiry is scoped to the sequence that scheduled it.
func TestStaleTimerCannotClearNewerNotice(t *testing.T) {
	m := &Model{}

	m.footer.show(noticeInfo, "first")
	firstSeq := m.footer.seq
	m.footer.dismiss()

	m.footer.show(noticeSuccess, "second")

	m.footer.expire(firstSeq) // first notice's timer fires late
	if m.footer.notice.Text != "second" {
		t.Fatalf("stale timer cleared newer notice: %+v", m.footer.notice)
	}

	m.footer.expire(m.footer.seq) // the right timer clears it
	if m.footer.notice.Text != "" {
		t.Fatalf("matching timer failed to clear: %+v", m.footer.notice)
	}
}

func TestAlertOutranksTransientNotices(t *testing.T) {
	m := &Model{}

	m.footer.show(noticeAlert, "session expired")

	if cmd := m.footer.show(noticeSuccess, "Marked watched"); cmd != nil {
		t.Fatal("suppressed notice must not schedule a timer")
	}
	if m.footer.notice.Text != "session expired" {
		t.Fatalf("transient notice displaced an alert: %+v", m.footer.notice)
	}

	// Another alert may replace it
	m.footer.show(noticeAlert, "library gone")
	if m.footer.notice.Text != "library gone" {
		t.Fatalf("alert failed to replace alert: %+v", m.footer.notice)
	}

	// Explicit dismiss always works
	m.footer.dismiss()
	if m.footer.notice.Text != "" {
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
			if m.footer.notice.Kind != noticeAlert || m.footer.notice.Text != authFailedStatusMsg {
				t.Fatalf("%s bypassed error classification: %+v", kind, m.footer.notice)
			}
		})
	}
}

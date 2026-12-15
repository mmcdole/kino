package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

// authFailedStatusMsg tells the user how to recover from a revoked/expired
// token. Shown persistently (not auto-cleared) since action is required.
const authFailedStatusMsg = "Session expired or revoked — press L to log out, then run kino to sign in again"

// noticeKind classifies footer notifications. The kind decides styling and
// lifetime — call sites never pick durations.
type noticeKind int

const (
	noticeInfo    noticeKind = iota // neutral event ("Launching: ...")
	noticeSuccess                   // completed action ("Marked watched: ...")
	noticeError                     // failed action; longer lifetime for reading
	noticeAlert                     // needs the user: persists until superseded by another alert or dismissed with Esc
)

// notice is the single footer notification slot.
type notice struct {
	Text string
	Kind noticeKind
}

const (
	noticeDurationShort = 3 * time.Second // info & success
	noticeDurationLong  = 6 * time.Second // errors
)

// clearNoticeMsg expires the notice with the matching sequence number.
// Carrying the sequence means a stale timer from an earlier notice can never
// clear a newer one.
type clearNoticeMsg struct{ Seq int }

// show posts a footer notification and returns its expiry timer command.
// Alerts return nil (no timer) and cannot be displaced by non-alert notices.
func (f *footer) show(kind noticeKind, text string) tea.Cmd {
	// Keep errors readable even when background operations finish.
	if f.notice.Kind >= noticeError && kind < f.notice.Kind {
		return nil
	}
	f.seq++
	f.notice = notice{Text: text, Kind: kind}

	if kind == noticeAlert {
		return nil
	}

	duration := noticeDurationShort
	if kind == noticeError {
		duration = noticeDurationLong
	}
	seq := f.seq
	return tea.Tick(duration, func(time.Time) tea.Msg {
		return clearNoticeMsg{Seq: seq}
	})
}

func (f *footer) report(scope string, err error) tea.Cmd {
	if err == nil || errors.Is(err, context.Canceled) {
		return nil
	}
	if errors.Is(err, media.ErrAuthFailed) {
		return f.show(noticeAlert, authFailedStatusMsg)
	}
	return f.show(noticeError, fmt.Sprintf("%s: %v", scope, err))
}

// An alert owns Esc even while the user is editing a filter.
func (f *footer) dismissAlert() bool {
	if f.notice.Kind != noticeAlert {
		return false
	}
	f.dismiss()
	return true
}

// dismiss removes the current notice unconditionally (explicit dismiss).
func (f *footer) dismiss() {
	f.notice = notice{}
}

// expire clears the notice only if seq still identifies it.
func (f *footer) expire(seq int) {
	if f.seq == seq {
		f.dismiss()
	}
}

package transport

import (
	"context"
	"io"
	"time"
)

// watchdog cancels a transfer that stops making progress.
//
// A total deadline is the wrong shape for downloads: a 57 MB ANTEX file over a
// slow FTP link legitimately takes minutes, while a connection that has silently
// died should be abandoned within seconds. The watchdog is a timer reset on
// every write; it fires only after StallTimeout with no data at all, including
// the wait for the first byte.
type watchdog struct {
	d time.Duration
	t *time.Timer
}

func newWatchdog(d time.Duration, cancel context.CancelCauseFunc) *watchdog {
	return &watchdog{d: d, t: time.AfterFunc(d, func() { cancel(ErrStalled) })}
}

// touch records progress.
func (w *watchdog) touch() { w.t.Reset(w.d) }

// stop disarms the watchdog once the transfer has ended.
func (w *watchdog) stop() { w.t.Stop() }

// progressWriter forwards writes and reports progress to the watchdog.
type progressWriter struct {
	w  io.Writer
	wd *watchdog
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 && p.wd != nil {
		p.wd.touch()
	}
	return n, err
}

// Package downloadidle bounds tool downloads by time without progress.
package downloadidle

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/cloudposse/atmos/pkg/perf"
)

// Watchdog cancels a request only when progress stops. The mutex
// and timestamp also protect against an expired timer callback racing a reset.
type Watchdog struct {
	mu           sync.Mutex
	timer        *time.Timer
	cancel       context.CancelCauseFunc
	idleTimeout  time.Duration
	lastProgress time.Time
	stopped      bool
	stalled      error
}

// New starts an idle window and uses stalled as the cancellation cause on expiry.
func New(parent context.Context, idleTimeout time.Duration, stalled error) (context.Context, *Watchdog) {
	defer perf.Track(nil, "downloadidle.New")()

	ctx, cancel := context.WithCancelCause(parent)
	w := &Watchdog{cancel: cancel, idleTimeout: idleTimeout, lastProgress: time.Now(), stalled: stalled}
	w.mu.Lock()
	w.timer = time.AfterFunc(idleTimeout, w.expire)
	w.mu.Unlock()
	return ctx, w
}

func (w *Watchdog) expire() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	if remaining := w.idleTimeout - time.Since(w.lastProgress); remaining > 0 {
		w.timer.Reset(remaining)
		return
	}
	w.stopped = true
	duration := w.idleTimeout.String()
	if w.idleTimeout%time.Minute == 0 {
		duration = fmt.Sprintf("%dm", w.idleTimeout/time.Minute)
	}
	w.cancel(fmt.Errorf("%w: no download progress for %s", w.stalled, duration))
}

// Progress starts a fresh idle window.
func (w *Watchdog) Progress() {
	defer perf.Track(nil, "downloadidle.Watchdog.Progress")()

	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.stopped {
		w.lastProgress = time.Now()
		w.timer.Reset(w.idleTimeout)
	}
}

// Stop releases the timer and cancels the child request context.
func (w *Watchdog) Stop() {
	defer perf.Track(nil, "downloadidle.Watchdog.Stop")()

	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	w.timer.Stop()
	w.cancel(context.Canceled)
}

// Reader renews the watchdog for each read that returns body bytes.
func (w *Watchdog) Reader(body io.Reader) io.Reader {
	defer perf.Track(nil, "downloadidle.Watchdog.Reader")()

	return &progressReader{body: body, watchdog: w}
}

type progressReader struct {
	body     io.Reader
	watchdog *Watchdog
}

func (r *progressReader) Read(p []byte) (int, error) {
	defer perf.Track(nil, "downloadidle.progressReader.Read")()

	n, err := r.body.Read(p)
	if n > 0 {
		r.watchdog.Progress()
	}
	return n, err
}

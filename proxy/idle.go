package proxy

import (
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"
)

// idleBody closes a response body that has produced no data for too long,
// so a stalled stream fails instead of hanging. Each read that returns data
// restarts the clock, so a long but active stream is never cut off.
type idleBody struct {
	io.ReadCloser
	timeout time.Duration
	timer   *time.Timer
	expired atomic.Bool
}

func newIdleBody(body io.ReadCloser, timeout time.Duration) *idleBody {
	b := &idleBody{ReadCloser: body, timeout: timeout}
	b.timer = time.AfterFunc(timeout, func() {
		b.expired.Store(true)
		_ = body.Close()
	})
	return b
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.expired.Load() {
		return n, fmt.Errorf("no response data received for %s: %w", b.timeout, os.ErrDeadlineExceeded)
	}
	if n > 0 {
		b.timer.Reset(b.timeout)
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	return b.ReadCloser.Close()
}

package agent

import (
	"errors"
	"sync"
	"time"
)

var errRunTimeout = errors.New("the run took too long")

// runClock ends a run after its time limit. It stands still while Actilo waits
// for the user, who may be away from the desk.
type runClock struct {
	mu      sync.Mutex
	timer   *time.Timer
	left    time.Duration
	started time.Time
	waiting int
}

// newRunClock starts a clock, or returns nil when there is no limit.
func newRunClock(limit time.Duration, end func()) *runClock {
	if limit <= 0 {
		return nil
	}
	return &runClock{timer: time.AfterFunc(limit, end), left: limit, started: time.Now()}
}

func (c *runClock) pause() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiting++; c.waiting == 1 && c.timer.Stop() {
		c.left -= time.Since(c.started)
	}
}

func (c *runClock) resume() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiting--; c.waiting == 0 {
		c.started = time.Now()
		c.timer.Reset(max(c.left, time.Second))
	}
}

func (c *runClock) stop() {
	if c != nil {
		c.timer.Stop()
	}
}

package native

import (
	"context"
	"sync"
	"time"
)

// expiringContext carries a deadline that the test expires on demand. A real timeout would
// race the plugin's start-up, which can take longer than any short deadline under the race
// detector; this context reports DeadlineExceeded only once the test calls expire.
type expiringContext struct {
	context.Context
	deadline time.Time
	done     chan struct{}
	once     sync.Once
}

func newExpiringContext(parent context.Context) *expiringContext {
	return &expiringContext{Context: parent, deadline: time.Now().Add(time.Hour), done: make(chan struct{})}
}

func (c *expiringContext) Deadline() (time.Time, bool) { return c.deadline, true }

func (c *expiringContext) Done() <-chan struct{} { return c.done }

func (c *expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// expire makes the context report that its deadline passed.
func (c *expiringContext) expire() { c.once.Do(func() { close(c.done) }) }

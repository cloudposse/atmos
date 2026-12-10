package output

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// DefaultLookupTimeout is the fixed limit of one live lookup (FR-007b). It has no retry and no setting.
const DefaultLookupTimeout = 30 * time.Second

// LoadFunc performs one live lookup.
type LoadFunc func(ctx context.Context) (Set, error)

type entry struct {
	done chan struct{}
	set  Set
	err  error
}

// Cache holds the results of live lookups for the duration of one Atmos command (FR-008b). It
// keeps one lookup for each source component, shares it between parallel readers, and remembers a
// failure so every reader sees the same error without a second call. Create one for each command;
// nothing is kept between commands.
type Cache struct {
	mu      sync.Mutex
	entries map[ComponentRef]*entry
	timeout time.Duration
}

// CacheOption configures a Cache.
type CacheOption func(*Cache)

// WithTimeout sets the limit of one lookup. It exists so tests do not wait 30 seconds.
func WithTimeout(d time.Duration) CacheOption {
	return func(c *Cache) { c.timeout = d }
}

// NewCache returns an empty cache.
func NewCache(opts ...CacheOption) *Cache {
	c := &Cache{entries: make(map[ComponentRef]*entry), timeout: DefaultLookupTimeout}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Get returns the cached result for ref, or runs load once and shares its result with every
// concurrent and later caller until Invalidate is called.
func (c *Cache) Get(ctx context.Context, ref ComponentRef, load LoadFunc) (Set, error) {
	defer perf.Track(nil, "output.Cache.Get")()

	c.mu.Lock()
	e, ok := c.entries[ref]
	if !ok {
		e = &entry{done: make(chan struct{})}
		c.entries[ref] = e
		c.mu.Unlock()
		c.run(ctx, ref, e, load)
	} else {
		c.mu.Unlock()
	}

	select {
	case <-e.done:
		return e.set, e.err
	case <-ctx.Done():
		return Set{}, ctx.Err()
	}
}

// run performs the lookup under the timeout and publishes the result to waiting readers.
func (c *Cache) run(ctx context.Context, ref ComponentRef, e *entry, load LoadFunc) {
	defer close(e.done)

	lookupCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	e.set, e.err = load(lookupCtx)
	if e.err != nil && errors.Is(lookupCtx.Err(), context.DeadlineExceeded) && !errors.Is(e.err, errUtils.ErrOutputLookupTimeout) {
		e.err = fmt.Errorf("%w: %s after %s: %w", errUtils.ErrOutputLookupTimeout, ref, c.timeout, e.err)
	}
}

// Invalidate drops the entry of a component. Call it after the component runs in the same command,
// so a later reader sees the new value. A reader that already holds the old entry keeps its result.
func (c *Cache) Invalidate(ref ComponentRef) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.entries, ref)
}

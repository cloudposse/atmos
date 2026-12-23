package component

import (
	"sync"

	"github.com/cloudposse/atmos/pkg/perf"
)

// DeferredExecMetadata holds an execution record that the executor has built but not yet sent.
// A command whose required after-hooks run after the executor returns (Cobra's PostRunE) owns
// the holder and flushes it once those hooks finish, so Atmos Pro never receives a result for a
// command that has not completed.
type DeferredExecMetadata struct {
	mu   sync.Mutex
	send func(postErr error)
}

// Defer stores the function that sends the record. A later call replaces an earlier one.
func (d *DeferredExecMetadata) Defer(send func(postErr error)) {
	defer perf.Track(nil, "component.DeferredExecMetadata.Defer")()

	d.mu.Lock()
	defer d.mu.Unlock()
	d.send = send
}

// Flush sends the held record at most once and reports whether one was sent. A non-nil postErr is
// the failure of the after-hooks, which the sender uses to classify the operation as failed.
// It is a no-op when nothing is held.
func (d *DeferredExecMetadata) Flush(postErr error) bool {
	defer perf.Track(nil, "component.DeferredExecMetadata.Flush")()

	if d == nil {
		return false
	}
	d.mu.Lock()
	send := d.send
	d.send = nil
	d.mu.Unlock()
	if send == nil {
		return false
	}
	send(postErr)
	return true
}

// WithDeferredExecMetadata makes the executor hand its execution record to d instead of sending it.
func WithDeferredExecMetadata(d *DeferredExecMetadata) ExecutionOption {
	defer perf.Track(nil, "component.WithDeferredExecMetadata")()

	return func(c *ExecutionOptions) {
		c.DeferredExecMetadata = d
	}
}

// DeferredExecMetadataFromOptions extracts the holder (if any) set via WithDeferredExecMetadata.
func DeferredExecMetadataFromOptions(opts ...ExecutionOption) *DeferredExecMetadata {
	defer perf.Track(nil, "component.DeferredExecMetadataFromOptions")()

	var cfg ExecutionOptions
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg.DeferredExecMetadata
}

// WithExecMetadataFailureMarker supplies the function that classifies an execution record's data as failed.
func WithExecMetadataFailureMarker(fn func(data any)) ExecutionOption {
	defer perf.Track(nil, "component.WithExecMetadataFailureMarker")()

	return func(c *ExecutionOptions) {
		c.ExecMetadataFailureMarker = fn
	}
}

// ExecMetadataFailureMarkerFromOptions extracts the marker (if any) set via WithExecMetadataFailureMarker.
func ExecMetadataFailureMarkerFromOptions(opts ...ExecutionOption) func(data any) {
	defer perf.Track(nil, "component.ExecMetadataFailureMarkerFromOptions")()

	var cfg ExecutionOptions
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg.ExecMetadataFailureMarker
}

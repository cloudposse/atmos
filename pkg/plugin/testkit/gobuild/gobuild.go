// Package gobuild compiles a Go module from a test, retrying when the go command fails only because a
// module or toolchain download was interrupted.
//
// Plugins such as plugins/terragrunt and plugins/auth-secrets are separate modules. Building one from a
// test downloads its dependencies, and sometimes a newer Go toolchain, that the root module's cache does
// not hold. A dropped connection to the module proxy (for example "stream error: ... INTERNAL_ERROR")
// would otherwise fail the test although the plugin compiles.
package gobuild

import (
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"time"

	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	defaultAttempts = 3
	defaultBackoff  = 2 * time.Second
)

// downloadContext matches output that comes from fetching a module, a checksum, or a toolchain.
var downloadContext = regexp.MustCompile(`(?i)(proxy\.golang\.org|sum\.golang\.org|golang\.org/toolchain|go: downloading|reading https?://|read "https?://|Get "https?://)`)

// transientFailure matches network failures that a later attempt can succeed past.
var transientFailure = regexp.MustCompile(`(?i)(stream error|INTERNAL_ERROR|unexpected EOF|connection reset|connection refused|broken pipe|i/o timeout|TLS handshake timeout|timeout awaiting response headers|context deadline exceeded|no such host|server misbehaving|temporary failure in name resolution|\b(500|502|503|504) (Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout))`)

// IsTransientDownloadFailure reports whether go command output shows a failed download that is worth
// retrying. Compile errors and other failures are not retried.
//
// The go command reports a failed download on one line that names the URL or module and the network
// error, so both must appear on the same line. A "go: downloading" line followed by an unrelated
// compile error such as "unexpected EOF" is not a download failure.
func IsTransientDownloadFailure(output []byte) bool {
	defer perf.Track(nil, "gobuild.IsTransientDownloadFailure")()

	for _, line := range bytes.Split(output, []byte("\n")) {
		if downloadContext.Match(line) && transientFailure.Match(line) {
			return true
		}
	}
	return false
}

type options struct {
	env      []string
	attempts int
	backoff  time.Duration
	run      func(*exec.Cmd) ([]byte, error)
	sleep    func(context.Context, time.Duration) error
}

// Option configures Build.
type Option func(*options)

// WithEnv sets the go command's environment. Nil keeps the current process environment.
func WithEnv(env []string) Option {
	defer perf.Track(nil, "gobuild.WithEnv")()

	return func(o *options) { o.env = env }
}

// WithAttempts sets how many times Build runs the go command at most. Values below 1 mean 1.
func WithAttempts(attempts int) Option {
	defer perf.Track(nil, "gobuild.WithAttempts")()

	return func(o *options) { o.attempts = attempts }
}

// WithBackoff sets the wait before the second attempt. Each later wait doubles.
func WithBackoff(backoff time.Duration) Option {
	defer perf.Track(nil, "gobuild.WithBackoff")()

	return func(o *options) { o.backoff = backoff }
}

// Build runs `go build <args>` in dir. When an attempt fails only because a download was interrupted, it
// waits and tries again. It returns the combined output and error of the last attempt.
func Build(ctx context.Context, dir string, args []string, opts ...Option) ([]byte, error) {
	defer perf.Track(nil, "gobuild.Build")()

	o := options{
		attempts: defaultAttempts,
		backoff:  defaultBackoff,
		run:      func(cmd *exec.Cmd) ([]byte, error) { return cmd.CombinedOutput() },
		sleep:    sleepContext,
	}
	for _, opt := range opts {
		opt(&o)
	}
	attempts := max(o.attempts, 1)

	wait := o.backoff
	for attempt := 1; ; attempt++ {
		cmd := exec.CommandContext(ctx, "go", append([]string{"build"}, args...)...) //nolint:gosec // Test helper: runs the go command with arguments chosen by the calling test.
		cmd.Dir = dir
		cmd.Env = o.env
		output, err := o.run(cmd)
		if err == nil || attempt >= attempts || !IsTransientDownloadFailure(output) {
			return output, err
		}
		// A cancelled wait ends the retries; the build failure is what the caller needs to see.
		if o.sleep(ctx, wait) != nil {
			return output, err
		}
		wait *= 2
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

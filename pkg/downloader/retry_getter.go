package downloader

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/hashicorp/go-getter"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
)

// retryAllSourcesBehavior is the edition behavior key for applying a source's retry policy to
// every remote getter. Projects pinned before it keep retrying Git downloads only.
const retryAllSourcesBehavior = "vendor.retry_all_sources"

// Getter schemes that keep their own handling: Git applies the retry policy itself (with its own
// transient-error rules and brokered-auth window), and file copies are local, so never retried.
const (
	gitGetterScheme  = "git"
	fileGetterScheme = "file"
)

// retryingGetter applies a source's retry policy to a remote go-getter Getter. Only transient
// failures are retried (see isTransientDownloadError), and whatever a failed attempt wrote to the
// download's destination is removed before the next attempt, so every attempt starts clean.
type retryingGetter struct {
	getter.Getter
	ctx     context.Context
	config  *schema.RetryConfig
	onRetry func(int)
	// beforeRetry, when set, runs before every attempt after the first. The HTTP getters use it
	// to drop the cache headers a failed attempt recorded, so only the successful response's
	// headers are returned with the download.
	beforeRetry func()
	// clock drives the backoff waits; nil uses the wall clock.
	clock retry.Clock
}

// exhaustedRetryError marks a download that already used its retry budget. A getter that is
// reached again through a nested download (for example an HTTP X-Terraform-Get redirect) must
// not retry the same failure a second time, which would multiply the configured attempts.
type exhaustedRetryError struct {
	err error
}

// Error returns the message of the final download error.
func (e *exhaustedRetryError) Error() string {
	defer perf.Track(nil, "downloader.exhaustedRetryError.Error")()

	return e.err.Error()
}

// Unwrap exposes the final download error to errors.Is and errors.As.
func (e *exhaustedRetryError) Unwrap() error {
	defer perf.Track(nil, "downloader.exhaustedRetryError.Unwrap")()

	return e.err
}

// Get downloads a directory, retrying transient failures from a clean destination.
func (g *retryingGetter) Get(dst string, u *url.URL) error {
	defer perf.Track(nil, "downloader.retryingGetter.Get")()

	return g.download(dst, u, g.Getter.Get)
}

// GetFile downloads a single file, retrying transient failures from a clean destination.
func (g *retryingGetter) GetFile(dst string, u *url.URL) error {
	defer perf.Track(nil, "downloader.retryingGetter.GetFile")()

	return g.download(dst, u, g.Getter.GetFile)
}

// ClientMode asks the getter for the download mode, retrying transient failures. Some getters
// (S3) list the remote location to decide, so this is a network call too.
func (g *retryingGetter) ClientMode(u *url.URL) (getter.ClientMode, error) {
	defer perf.Track(nil, "downloader.retryingGetter.ClientMode")()

	var mode getter.ClientMode
	err := g.run(u, func() error { return nil }, func() error {
		var err error
		mode, err = g.Getter.ClientMode(attemptURL(u))
		return err
	})
	return mode, err
}

// download snapshots the destination, then runs fetch under the retry policy, restoring the
// destination to its snapshot between attempts. When the destination cannot be inspected, the
// download runs once: without a snapshot a retry could not tell partial output from the caller's.
// A destination that already holds content (a file, or a directory with entries) also runs once:
// a failed attempt can leave it partly overwritten, and a retry could return those bytes as part of
// a successful download.
func (g *retryingGetter) download(dst string, u *url.URL, fetch func(string, *url.URL) error) error {
	snapshot, err := snapshotDestination(dst)
	if err != nil {
		log.Debug("Cannot inspect the download destination; downloading without retries", "path", dst, "error", err)
		return fetch(dst, u)
	}
	if snapshot.holdsCallerContent() {
		log.Debug("The download destination already holds content; downloading without retries", "path", dst)
		return fetch(dst, u)
	}
	return g.run(u, snapshot.reset, func() error { return fetch(dst, attemptURL(u)) })
}

// attemptURL returns a copy of the source URL for one attempt. Some getters change the URL they
// are given (the Mercurial getter trims the file name from the path), and a retry must start
// from the original source, not from what a failed attempt left behind.
func attemptURL(u *url.URL) *url.URL {
	copied := *u
	return &copied
}

// run executes attempt under the retry policy, calling reset before every attempt after the first.
func (g *retryingGetter) run(u *url.URL, reset, attempt func() error) error {
	if err := retry.Validate(g.config); err != nil {
		return err
	}
	attempts := 0
	var lastErr error
	err := retry.New(*g.config, retry.WithClock(g.clock)).ExecuteWithPredicate(g.ctx, func() error {
		attempts++
		if attempts > 1 {
			if err := reset(); err != nil {
				return fmt.Errorf("%w: %w", errUtils.ErrDownloadRetryCleanup, err)
			}
			if g.beforeRetry != nil {
				g.beforeRetry()
			}
			g.reportRetry(attempts, u)
		}
		lastErr = attempt()
		return lastErr
	}, func(err error) bool { return isTransientDownloadError(g.ctx, err) })
	return finishRetry(err, lastErr, attempts)
}

// finishRetry keeps the last download error next to a budget error, which on its own would hide
// why the download failed, and marks a failure that already retried so no outer getter retries it.
func finishRetry(err, lastErr error, attempts int) error {
	if err == nil {
		return nil
	}
	var budget retry.MaxElapsedTimeError
	if errors.As(err, &budget) && lastErr != nil && !errors.Is(err, lastErr) {
		err = errors.Join(err, lastErr)
	}
	if attempts > 1 {
		return &exhaustedRetryError{err: err}
	}
	return err
}

func (g *retryingGetter) reportRetry(attempt int, u *url.URL) {
	if g.onRetry != nil {
		g.onRetry(attempt)
		return
	}
	// RedactSource drops the query and fragment too, which can carry signed-URL credentials;
	// url.URL.Redacted masks only the password.
	log.Info("Retrying download", "attempt", attempt, "source", RedactSource(u.String()))
}

// applySourceRetry wraps every remote getter except Git in the source's retry policy. Git keeps
// its own retry, file copies are local, and a missing or single-attempt policy wraps nothing,
// exactly as Git treats it. Projects pinned before retryAllSourcesBehavior keep Git-only retries.
//
// The capture argument, when set, is the HTTP getters' header capture; it is cleared before every
// HTTP retry.
func (f *goGetterClientFactory) applySourceRetry(ctx context.Context, getters map[string]getter.Getter, capture *metadataCapturingTransport) error {
	if !retryConfigured(f.retryConfig) {
		return nil
	}
	enabled, err := retryAllSources(f.atmosConfig)
	if err != nil || !enabled {
		return err
	}
	for scheme, native := range getters {
		if scheme == gitGetterScheme || scheme == fileGetterScheme {
			continue
		}
		wrapped := &retryingGetter{Getter: native, ctx: ctx, config: f.retryConfig, onRetry: f.onRetry, clock: f.retryClock}
		if capture != nil && (scheme == "http" || scheme == "https") {
			wrapped.beforeRetry = capture.reset
		}
		getters[scheme] = wrapped
	}
	return nil
}

// retryConfigured mirrors the Git getter: no policy, or an explicit single attempt, means no retry.
// An empty policy (`retry: {}`) sets no field and also makes a single attempt, so it wraps nothing.
func retryConfigured(config *schema.RetryConfig) bool {
	return !retry.IsEmpty(config) && (config.MaxAttempts == nil || *config.MaxAttempts != 1)
}

// retryAllSources reports whether the active edition retries every remote source. Unpinned
// projects do; a malformed pin is returned as an error instead of silently selecting either path.
func retryAllSources(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	return edition.BehaviorChanged(pin, retryAllSourcesBehavior)
}

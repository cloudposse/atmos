package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosgit "github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Measure a real Retry-After interval through the public Push path without
// coupling the timing assertion to twelve competing Git subprocesses.
func TestHTTPRetryAfterWallClockCooldown(t *testing.T) {
	testHTTPPublishers(t, 1, false)
}

// Exercise twelve independent publishers against the same branch over smart HTTP.
// Each receives a 429 before contending for the ref; no lock serializes publication.
// Only retry scheduling is virtual: Git, HTTP, recovery, and the execution deadline
// remain real. TestHTTPRetryAfterWallClockCooldown separately checks elapsed time.
func TestHTTPConcurrentPublishersRecoverFromThrottling(t *testing.T) {
	testHTTPPublishers(t, 12, true)
}

func testHTTPPublishers(t *testing.T, publishers int, virtualScheduling bool) {
	t.Helper()
	requireGitBinary(t)
	env := gitTestEnv(t)
	root := t.TempDir()
	bare := filepath.Join(root, "repo.git")
	httpPublisherGitRun(t, env, "", "init", "--bare", bare)
	httpPublisherGitRun(t, env, bare, "config", "http.receivepack", "true")
	seed := t.TempDir()
	httpPublisherGitRun(t, env, seed, "init")
	writeFile(t, filepath.Join(seed, "manifest.yaml"), "image: v1\n")
	httpPublisherGitRun(t, env, seed, "add", ".")
	httpPublisherGitRun(t, env, seed, "commit", "-m", "seed")
	httpPublisherGitRun(t, env, seed, "push", bare, "main")
	backend := &cgi.Handler{
		Path:   filepath.Join(strings.TrimSpace(httpPublisherGitRun(t, env, "", "--exec-path")), "git-http-backend"),
		Env:    append(env, "GIT_PROJECT_ROOT="+root, "GIT_HTTP_EXPORT_ALL=1"),
		Logger: log.New(io.Discard, "", 0),
		Stderr: io.Discard,
	}
	var mu sync.Mutex
	first := map[string]time.Time{}
	second := map[string]time.Duration{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		mu.Lock()
		at, seen := first[client]
		if !seen {
			first[client] = time.Now()
		} else if _, recorded := second[client]; !recorded {
			second[client] = time.Since(at)
		}
		mu.Unlock()
		if !seen {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		r.URL.Path = "/" + path
		backend.ServeHTTP(w, r)
	}))
	defer server.Close()
	workdirs := make([]string, publishers)
	for i := range workdirs {
		workdirs[i] = t.TempDir()
		httpPublisherGitRun(t, env, "", "clone", seed, workdirs[i])
		writeFile(t, filepath.Join(workdirs[i], fmt.Sprintf("app-%d.yaml", i)), "image: v2\n")
		httpPublisherGitRun(t, env, workdirs[i], "add", ".")
		httpPublisherGitRun(t, env, workdirs[i], "commit", "-m", fmt.Sprintf("publish app %d", i))
	}
	start := make(chan struct{})
	type result struct {
		publisher int
		err       error
		waits     []time.Duration
		elapsed   time.Duration
		phases    []httpPublisherPhase
	}
	results := make(chan result, publishers)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for i, dir := range workdirs {
		go func() {
			<-start
			opts := &atmosgit.PushOptions{RepoContext: atmosgit.RepoContext{Workdir: dir, Env: env, Remote: fmt.Sprintf("%s/client-%d/repo.git", server.URL, i), Branch: "main"}, Retry: &schema.RetryConfig{MaxAttempts: new(16), MaxElapsedTime: new(30 * time.Second), RandomJitter: new(0.5), BackoffStrategy: schema.BackoffExponential, InitialDelay: new(50 * time.Millisecond), MaxDelay: new(time.Second)}}
			started := time.Now()
			runner := &httpPublisherRunner{Runner: atmosgit.NewExecRunner()}
			provider := New(WithRunner(runner))
			outcome := result{publisher: i}
			if virtualScheduling {
				clock := &advancingPushClock{}
				outcome.err = provider.pushWithRetry(ctx, opts, opts.Retry, retry.WithClock(clock))
				outcome.waits = clock.waits
			} else {
				outcome.err = provider.Push(ctx, opts)
			}
			outcome.elapsed = time.Since(started)
			outcome.phases = runner.phases
			results <- outcome
		}()
	}
	close(start)
	for range publishers {
		outcome := <-results
		assert.True(t, outcome.err == nil,
			"publisher %d: class=%s elapsed=%s scheduled_retries=%d waits=%v phases=%+v",
			outcome.publisher, httpPublisherErrorClass(outcome.err), outcome.elapsed, len(outcome.waits), outcome.waits, outcome.phases)
		if virtualScheduling && assert.NotEmpty(t, outcome.waits, "publisher %d", outcome.publisher) {
			assert.GreaterOrEqual(t, outcome.waits[0], time.Second, "publisher %d", outcome.publisher)
			assert.LessOrEqual(t, outcome.waits[0], 1500*time.Millisecond, "publisher %d", outcome.publisher)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, second, publishers)
	if !virtualScheduling {
		for client, elapsed := range second {
			require.GreaterOrEqual(t, elapsed, time.Second, client)
		}
	}
	for i := range publishers {
		require.Equal(t, "image: v2\n", httpPublisherGitRun(t, env, bare, "show", fmt.Sprintf("main:app-%d.yaml", i)))
	}
	require.Equal(t, fmt.Sprint(publishers+1), strings.TrimSpace(httpPublisherGitRun(t, env, bare, "rev-list", "--count", "main")))
}

// Record only fixed phase and outcome labels. This wrapper is owned by one
// publisher goroutine and passes the original result back to the retry logic.
type httpPublisherRunner struct {
	atmosgit.Runner
	phases []httpPublisherPhase
}

type httpPublisherPhase struct {
	Phase   string
	Elapsed time.Duration
	Class   string
}

func (r *httpPublisherRunner) Run(ctx context.Context, command string, args []string, opts *atmosgit.RunOptions) (atmosgit.RunResult, error) {
	started := time.Now()
	result, err := r.Runner.Run(ctx, command, args, opts)
	phase := "other"
	switch {
	case len(args) > 0 && args[0] == "push":
		phase = "push"
	case len(args) > 0 && args[0] == "pull":
		phase = "pull"
	}
	class := httpPublisherErrorClass(err)
	if err != nil && ctx.Err() != nil {
		class = httpPublisherErrorClass(ctx.Err())
	} else if class == "git-exit" {
		switch {
		case isRateLimited(&result):
			class = "rate-limited"
		case retryablePushResult(result, nil):
			class = "push-rejected"
		}
	}
	r.phases = append(r.phases, httpPublisherPhase{Phase: phase, Elapsed: time.Since(started), Class: class})
	return result, err
}

func httpPublisherErrorClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, errUtils.ErrGitRateLimited):
		return "rate-limited"
	case errors.Is(err, errUtils.ErrGitPushRejected):
		return "push-rejected"
	case errors.Is(err, errUtils.ErrGitCommandExited):
		return "git-exit"
	default:
		return "other"
	}
}

func httpPublisherGitRun(t *testing.T, env []string, dir string, args ...string) string {
	t.Helper()
	result, err := atmosgit.NewExecRunner().Run(context.Background(), "git", args, &atmosgit.RunOptions{Dir: dir, Env: env})
	require.True(t, err == nil, "synthetic fixture Git command failed: class=%s", httpPublisherErrorClass(err))
	return result.Stdout
}

func TestHTTPPushDoesNotRetryBeforeLongCooldown(t *testing.T) {
	requireGitBinary(t)
	env := gitTestEnv(t)
	dir := t.TempDir()
	gitRun(t, env, dir, "init")
	gitRun(t, env, dir, "commit", "--allow-empty", "-m", "seed")
	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	err := New().Push(t.Context(), &atmosgit.PushOptions{RepoContext: atmosgit.RepoContext{Workdir: dir, Env: env, Remote: server.URL, Branch: "main"}, Retry: &schema.RetryConfig{MaxAttempts: new(4), MaxElapsedTime: new(10 * time.Second)}})
	require.ErrorIs(t, err, errUtils.ErrGitRateLimited)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, 1, requests, "a cooldown exceeding the budget must not send another request")
}

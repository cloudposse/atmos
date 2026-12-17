package process

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/signals"
)

const shutdownHelperDirEnv = "_ATMOS_TEST_SHUTDOWN_HELPER_DIR"

const shutdownHelperOutputEnv = "_ATMOS_TEST_SHUTDOWN_HELPER_OUTPUT"

type shortProcessWriter struct{}

func (shortProcessWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

type failingProcessReader struct {
	err  error
	read chan struct{}
}

func (r failingProcessReader) Read([]byte) (int, error) {
	close(r.read)
	return 0, r.err
}

func TestRun_ShutdownPreservesInputReadFailure(t *testing.T) {
	skipOnWindows(t)
	readErr := errors.New("synthetic stdin failure")
	for _, tc := range []struct {
		name string
		err  error
	}{{"read failure", readErr}, {"normal EOF", io.EOF}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			dir := t.TempDir()
			killAtCleanup(t, dir, "child")
			binary, err := os.Executable()
			require.NoError(t, err)
			read := make(chan struct{})
			done := runAsync(ctx, &TaskSpec{
				Command: binary, Args: []string{"-test.run=^TestOwnedShutdownHelper$"},
				Env:     append(os.Environ(), shutdownHelperDirEnv+"="+dir, shutdownHelperOutputEnv+"=success"),
				Streams: Streams{Stdin: failingProcessReader{err: tc.err, read: read}}, ForwardSignals: true,
			})
			waitForPID(t, dir, "child")
			select {
			case <-read:
			case <-time.After(pidWait):
				t.Fatal("stdin copy did not run")
			}
			require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
			awaitShutdownHelperFile(t, dir, "received")
			require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))
			result := awaitRun(t, done)
			assert.True(t, result.ShutdownForwarded)
			if errors.Is(tc.err, io.EOF) {
				require.NoError(t, result.Err)
				assert.True(t, result.Success())
			} else {
				require.ErrorIs(t, result.Err, readErr)
				assert.NotErrorIs(t, result.Err, context.Canceled)
				assert.False(t, result.Success())
			}
		})
	}
}

func TestRun_ShutdownPreservesOutputCopyFailure(t *testing.T) {
	skipOnWindows(t)
	copyErr := errors.New("synthetic shutdown output failure")
	for _, tc := range []struct {
		name   string
		stream string
		writer io.Writer
		err    error
	}{
		{name: "stdout error", stream: "stdout", writer: failingProcessWriter{err: copyErr}, err: copyErr},
		{name: "stderr error", stream: "stderr", writer: failingProcessWriter{err: copyErr}, err: copyErr},
		{name: "stdout short write", stream: "stdout", writer: shortProcessWriter{}, err: io.ErrShortWrite},
		{name: "stderr short write", stream: "stderr", writer: shortProcessWriter{}, err: io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, release := signals.WithShutdownContext(t.Context())
			defer release()
			dir := t.TempDir()
			killAtCleanup(t, dir, "child")
			binary, err := os.Executable()
			require.NoError(t, err)
			streams := Streams{Stdout: io.Discard, Stderr: io.Discard}
			if tc.stream == "stdout" {
				streams.Stdout = tc.writer
			} else {
				streams.Stderr = tc.writer
			}
			done := runAsync(ctx, &TaskSpec{
				Command: binary, Args: []string{"-test.run=^TestOwnedShutdownHelper$"},
				Env:     append(os.Environ(), shutdownHelperDirEnv+"="+dir, shutdownHelperOutputEnv+"="+tc.stream),
				Streams: streams, ForwardSignals: true,
			})
			waitForPID(t, dir, "child")
			require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
			awaitShutdownHelperFile(t, dir, "received")
			require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))

			result := awaitRun(t, done)

			assert.True(t, result.ShutdownForwarded)
			require.ErrorIs(t, result.Err, tc.err)
			assert.ErrorIs(t, result.OutputErr, tc.err)
			assert.NotErrorIs(t, result.Err, context.Canceled, "report the write failure independently of handled shutdown")
			assert.True(t, result.Canceled)
			assert.False(t, result.Success())
		})
	}
}

// TestRun_OwnedTerminalShutdown verifies signal forwarding, waits for child cleanup, and preserves the child
// exit status.
func TestRun_OwnedTerminalShutdown(t *testing.T) {
	skipOnWindows(t)
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			original := stdinIsTerminal
			stdinIsTerminal = func(io.Reader) bool { return true }
			t.Cleanup(func() { stdinIsTerminal = original })
			ctx, release := signals.WithShutdownContext(context.Background())
			t.Cleanup(release)
			dir := t.TempDir()
			killAtCleanup(t, dir, "child")
			binary, err := os.Executable()
			require.NoError(t, err)
			stdin, err := os.CreateTemp(dir, "stdin-")
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, stdin.Close()) })
			done := runAsync(ctx, &TaskSpec{
				Command: binary, Args: []string{"-test.run=^TestOwnedShutdownHelper$"},
				Env:     append(os.Environ(), shutdownHelperDirEnv+"="+dir),
				Streams: Streams{Stdin: stdin}, ForwardSignals: true,
			})
			pid := waitForPID(t, dir, "child")
			// A terminal-like stdin without a shared foreground terminal group
			// does not deliver a parent-only interrupt to the child.
			require.True(t, signals.HandleShutdownSignal(sig))
			awaitShutdownHelperFile(t, dir, "received")
			select {
			case <-done:
				t.Fatal("the runner must wait for the child's signal handler")
			case <-time.After(100 * time.Millisecond):
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), nil, 0o600))
			result := awaitRun(t, done)
			assert.True(t, result.ShutdownForwarded, "record successful forwarding independently of the final context")
			assert.Equal(t, 7, result.ExitCode, "Ctrl-C must not be delivered twice")
			var exitErr *exec.ExitError
			require.ErrorAs(t, result.Err, &exitErr)
			assert.Equal(t, 7, exitErr.ExitCode())
			requireGone(t, pid, "terminal child")
		})
	}
}

func TestRun_ShutdownAfterChildExitIsNotForwarded(t *testing.T) {
	skipOnWindows(t)
	ctx, release := signals.WithShutdownContext(t.Context())
	defer release()
	input, output, err := os.Pipe()
	require.NoError(t, err)
	defer input.Close()
	defer output.Close()
	dir := t.TempDir()
	killAtCleanup(t, dir, "child")
	spec := helperSpec(t, modeInput, dir, nil)
	spec.Streams.Stdin = input
	spec.ForwardSignals = true
	waited := make(chan struct{})
	resume := make(chan struct{})
	done := make(chan runOutcome, 1)
	go func() {
		done <- runOutcome{result: DefaultRunner{}.run(ctx, &spec, func(cmd *exec.Cmd) error {
			err := cmd.Wait()
			close(waited)
			<-resume
			return err
		})}
	}()
	// Pause after Cmd.Wait returns, before runner bookkeeping. processGone
	// accepts zombies and cannot establish this boundary.
	func() {
		defer close(resume)
		waitForPID(t, dir, "child")
		require.NoError(t, output.Close())
		select {
		case <-waited:
		case <-time.After(pidWait):
			t.Fatal("Cmd.Wait did not finish")
		}
		require.True(t, signals.HandleShutdownSignal(syscall.SIGTERM))
	}()
	result := awaitRun(t, done)

	require.NoError(t, result.Err)
	assert.Equal(t, 0, result.ExitCode)
	assert.Equal(t, syscall.SIGTERM, signals.CancellationSignal(ctx))
	assert.False(t, result.ShutdownForwarded, "a late signal did not reach the completed child")
}

// TestOwnedShutdownHelper runs the subprocess signal handler and detects duplicate signal delivery before
// exiting.
func TestOwnedShutdownHelper(t *testing.T) {
	dir := os.Getenv(shutdownHelperDirEnv)
	if dir == "" {
		return
	}
	incoming := make(chan os.Signal, 2)
	signal.Notify(incoming, os.Interrupt, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(incoming) })
	writePIDFile(dir, "child")
	select {
	case <-incoming:
		require.NoError(t, os.WriteFile(filepath.Join(dir, "received"), nil, 0o600))
	case <-time.After(pidWait):
		t.Fatal("the child did not receive the shutdown signal")
	}
	deadline := time.Now().Add(pidWait)
	for time.Now().Before(deadline) {
		select {
		case <-incoming:
			os.Exit(99)
		case <-time.After(10 * time.Millisecond):
		}
		if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
			if stream := os.Getenv(shutdownHelperOutputEnv); stream != "" {
				output := os.Stdout
				if stream == "stderr" {
					output = os.Stderr
				}
				_, _ = io.WriteString(output, "shutdown output")
				os.Exit(0)
			}
			os.Exit(7)
		}
	}
	t.Fatal("the child was not released")
}

func awaitShutdownHelperFile(t *testing.T, dir, name string) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}, pidWait, 10*time.Millisecond, "helper file %s was not written (pid %s)", name, strconv.Itoa(readPID(dir, "child")))
}

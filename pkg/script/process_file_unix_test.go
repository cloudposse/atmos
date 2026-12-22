//go:build unix

package script

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"golang.org/x/sys/unix"

	errUtils "github.com/cloudposse/atmos/errors"
)

// fifoOpenBound is how long opening a FIFO stdin_file may take before the test treats the open
// as blocked. The fixed open returns at once.
const fifoOpenBound = 5 * time.Second

// TestStdinFileFIFOFailsFast verifies that a stdin_file naming a FIFO with no writer is refused
// at once for exec.run and exec.pipeline, instead of blocking in open before the child starts,
// where neither the timeout nor cancellation applies.
func TestStdinFileFIFOFailsFast(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "input.fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	runner := NewMockRunner(gomock.NewController(t))
	calls := map[string]func() error{
		"exec.run": func() error {
			_, err := RunProcess(t.Context(), runner, &ProcessCall{Argv: []string{"tool"}, StdinFile: fifo})
			return err
		},
		"exec.pipeline": func() error {
			_, err := RunPipeline(t.Context(), runner, &PipelineCall{Stages: [][]string{{"a"}, {"b"}}, StdinFile: fifo})
			return err
		},
	}
	for name, call := range calls {
		done := make(chan error, 1)
		go func() { done <- call() }()
		select {
		case err := <-done:
			require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid, name)
			assert.Contains(t, err.Error(), "is not a regular file or character device", name)
		case <-time.After(fifoOpenBound):
			t.Fatalf("%s: opening a FIFO stdin_file blocked", name)
		}
	}
}

// TestStdinFileDescriptorIsBlocking verifies that the descriptor handed to the child is in
// blocking mode, although it was opened non-blocking to keep a FIFO from hanging the open.
func TestStdinFileDescriptorIsBlocking(t *testing.T) {
	t.Parallel()
	input := filepath.Join(t.TempDir(), "input.txt")
	require.NoError(t, os.WriteFile(input, []byte("data"), 0o600))
	file, err := openInputFile(input)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })

	raw, err := file.SyscallConn()
	require.NoError(t, err)
	var flags int
	var flagsErr error
	require.NoError(t, raw.Control(func(fd uintptr) { flags, flagsErr = unix.FcntlInt(fd, unix.F_GETFL, 0) }))
	require.NoError(t, flagsErr)
	assert.Zero(t, flags&unix.O_NONBLOCK, "the child must read a blocking descriptor")
}

// TestStdinFileAcceptsCharacterDevice verifies that a character device such as /dev/null is accepted,
// because it never waits for a writer the way a FIFO does.
func TestStdinFileAcceptsCharacterDevice(t *testing.T) {
	t.Parallel()
	file, err := openInputFile(os.DevNull)
	require.NoError(t, err)
	require.NoError(t, file.Close())
}

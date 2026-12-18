package process

import (
	"io"
	"os"
	"os/exec"
	"reflect"
	"sync"

	"github.com/cloudposse/atmos/pkg/perf"
)

// streamErrors preserves the first I/O failure independently of Cmd.Wait,
// which can prefer a context cancellation over the copying goroutine's error.
type streamErrors struct {
	mu    sync.Mutex
	first error
}

func trackOutputErrors(cmd *exec.Cmd) *streamErrors {
	failures := &streamErrors{}
	wrap := func(w io.Writer) io.Writer {
		if _, direct := w.(*os.File); direct || w == nil {
			return w // Preserve inherited file descriptors and terminal behavior.
		}
		return outputErrorWriter{writer: w, failures: failures}
	}
	// Keep os/exec's single-pipe behavior for identical comparable destinations.
	shared := cmd.Stdout != nil && reflect.ValueOf(cmd.Stdout).Comparable() && cmd.Stdout == cmd.Stderr
	cmd.Stdout = wrap(cmd.Stdout)
	if shared {
		cmd.Stderr = cmd.Stdout
	} else {
		cmd.Stderr = wrap(cmd.Stderr)
	}
	return failures
}

func trackInputErrors(cmd *exec.Cmd) *streamErrors {
	if _, direct := cmd.Stdin.(*os.File); direct || cmd.Stdin == nil {
		return nil
	}
	failures := &streamErrors{}
	cmd.Stdin = inputErrorReader{reader: cmd.Stdin, failures: failures}
	return failures
}

func (e *streamErrors) err() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.first
}

func (e *streamErrors) record(err error) {
	if err == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.first == nil {
		e.first = err
	}
}

type inputErrorReader struct {
	reader   io.Reader
	failures *streamErrors
}

func (r inputErrorReader) Read(p []byte) (int, error) {
	defer perf.Track(nil, "process.inputErrorReader.Read")()

	n, err := r.reader.Read(p)
	if err != io.EOF {
		r.failures.record(err)
	}
	return n, err
}

type outputErrorWriter struct {
	writer   io.Writer
	failures *streamErrors
}

func (w outputErrorWriter) Write(p []byte) (int, error) {
	defer perf.Track(nil, "process.outputErrorWriter.Write")()

	n, err := w.writer.Write(p)
	observed := err
	if observed == nil && n >= 0 && n < len(p) {
		observed = io.ErrShortWrite
	}
	w.failures.record(observed)
	return n, err
}

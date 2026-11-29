package step

import (
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/hashfile"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// Bound how much of a response body is read into memory to protect against
	// large/error endpoint responses spiking memory. A larger body fails the
	// attempt; `response_file` streams bodies of any size to disk instead.
	httpMaxResponseBodyBytes int64 = 4 << 20 // 4 MiB.

	// Bound how much of a rejected response is kept when the body streams to
	// `response_file`: the snippet becomes the result value and feeds
	// `retry.conditions`, and the destination file is left untouched.
	httpRejectedBodyBytes int64 = 64 << 10 // 64 KiB.

	// The temporary file a response streams into sits next to the destination,
	// so the final rename never crosses a filesystem.
	httpResponseFilePattern = ".atmos-http-*.part"

	// A response file is private to its owner, like other files Atmos writes from a response.
	httpResponseFileMode os.FileMode = 0o600

	metaResponseFile = "response_file"
	metaBytes        = "bytes"
	metaError        = "error"
)

// httpResponseFile is a resolved `response_file` destination and its optional checksum.
type httpResponseFile struct {
	path     string
	checksum *hashfile.Checksum
}

// prepareHTTPResponseFile resolves `response_file` against the working directory, parses
// `checksum`, and checks the destination before any request is sent.
func (h *HTTPHandler) prepareHTTPResponseFile(step *schema.WorkflowStep, vars *Variables) (*httpResponseFile, error) {
	if step.ResponseFile == "" {
		return nil, nil
	}
	path, err := h.ResolveInWorkingDirectory(step, vars, step.ResponseFile, "response_file")
	if err != nil {
		return nil, err
	}
	if path, err = filepath.Abs(path); err != nil {
		return nil, responseFileError(step, path, err, "cannot resolve the path")
	}
	sink := &httpResponseFile{path: path}
	if step.Checksum != "" {
		raw, err := resolveField(vars, step.Name, "checksum", step.Checksum)
		if err != nil {
			return nil, err
		}
		checksum, err := parseHTTPChecksum(step, raw)
		if err != nil {
			return nil, err
		}
		sink.checksum = &checksum
	}
	if err := checkResponseFileDestination(step, path); err != nil {
		return nil, err
	}
	return sink, nil
}

// checkResponseFileDestination refuses a symbolic link, a path that is not a regular file, and a
// destination whose parent directory does not exist.
func checkResponseFileDestination(step *schema.WorkflowStep, path string) error {
	info, err := os.Lstat(path)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return responseFileError(step, path, nil, "the destination is a symbolic link")
	case err == nil && !info.Mode().IsRegular():
		return responseFileError(step, path, nil, "the destination is not a regular file")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return responseFileError(step, path, err, "the destination cannot be inspected")
	}
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil || !parent.IsDir() {
		return responseFileError(step, path, err, "the parent directory does not exist")
	}
	return nil
}

func responseFileError(step *schema.WorkflowStep, path string, cause error, explanation string) error {
	return errUtils.Build(errUtils.ErrHTTPStepResponseFileInvalid).
		WithCause(cause).
		WithExplanationf("Cannot write `response_file` %s: %s.", path, explanation).
		WithContext("step", step.Name).
		WithContext("response_file", path).
		WithHint("Point `response_file` at a regular file in an existing directory").
		Err()
}

func parseHTTPChecksum(step *schema.WorkflowStep, raw string) (hashfile.Checksum, error) {
	checksum, err := hashfile.ParseChecksum(raw)
	if err != nil {
		return hashfile.Checksum{}, errUtils.Build(errUtils.ErrHTTPStepInvalidChecksum).
			WithCause(err).
			WithContext("step", step.Name).
			WithContext("checksum", raw).
			WithHintf("Write `checksum` as <algorithm>:<hex>, using one of: %s", strings.Join(hashfile.AlgorithmNames(), ", ")).
			Err()
	}
	return checksum, nil
}

// validateHTTPResponseFile checks the response_file, checksum, and expect combination. A checksum
// that could be a template under any configured delimiters is parsed when the step runs, because
// the step template delimiters are not known at validation time.
func validateHTTPResponseFile(step *schema.WorkflowStep) error {
	if step.Checksum != "" && step.ResponseFile == "" {
		return errUtils.Build(errUtils.ErrHTTPStepChecksumRequiresFile).
			WithContext("step", step.Name).
			WithHint("Set `response_file` so the body streams to disk and its digest can be verified").
			Err()
	}
	if step.ResponseFile != "" && step.Expect != nil && len(step.Expect.Response) > 0 {
		return errUtils.Build(errUtils.ErrHTTPStepResponseFileExpect).
			WithExplanation("A body that streams to `response_file` is never held in memory, so `expect.response` has nothing to match.").
			WithContext("step", step.Name).
			WithHint("Use `checksum` to verify the file, or drop `response_file` to match the body in memory").
			Err()
	}
	if step.Checksum != "" && !scriptPathMayBeTemplated(step.Checksum) {
		if _, err := parseHTTPChecksum(step, step.Checksum); err != nil {
			return err
		}
	}
	return nil
}

// newHTTPResult builds the step result for a received response.
func newHTTPResult(resp *http.Response, body string) *StepResult {
	return NewStepResult(body).
		WithMetadata(metaStatusCode, resp.StatusCode).
		WithMetadata(metaStatus, resp.Status).
		WithMetadata(metaResponseHeaders, flattenHeaders(resp.Header))
}

// bufferHTTPResponse reads the body into memory, failing the attempt when it exceeds limit.
func bufferHTTPResponse(resp *http.Response, expect *httpExpect, limit int64) (*StepResult, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, &httpError{transport: true, cause: err}
	}
	if int64(len(body)) > limit {
		return newHTTPResult(resp, ""), &httpError{
			statusCode: resp.StatusCode,
			status:     resp.Status,
			reason:     reasonTooLarge,
			limit:      limit,
		}
	}
	result := newHTTPResult(resp, string(body))
	if reason := expect.check(resp.StatusCode, string(body)); reason != reasonNone {
		return result, &httpError{statusCode: resp.StatusCode, status: resp.Status, body: string(body), reason: reason}
	}
	return result, nil
}

// streamHTTPResponse writes an accepted body to the response file. A rejected status keeps a
// bounded snippet of the body as the result value and leaves the destination untouched.
func streamHTTPResponse(resp *http.Response, expect *httpExpect, sink *httpResponseFile) (*StepResult, error) {
	result := newHTTPResult(resp, "")
	if reason := expect.checkStatus(resp.StatusCode); reason != reasonNone {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, httpRejectedBodyBytes))
		result.Value = string(snippet)
		return result, &httpError{statusCode: resp.StatusCode, status: resp.Status, body: string(snippet), reason: reason}
	}
	written, err := sink.write(resp.Body)
	if err != nil {
		var httpErr *httpError
		if !errors.As(err, &httpErr) {
			return result, err
		}
		httpErr.statusCode, httpErr.status = resp.StatusCode, resp.Status
		if httpErr.transport {
			return nil, httpErr
		}
		return result, httpErr
	}
	return result.WithMetadata(metaResponseFile, sink.path).WithMetadata(metaBytes, written), nil
}

// trackedReader remembers a read failure, so a failed copy can be told apart from a failed write.
type trackedReader struct {
	r   io.Reader
	err error
}

//nolint:lintroller // Hot-path io.Reader wrapper; perf tracking per Read would dominate the copy.
func (t *trackedReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		t.err = err
	}
	return n, err
}

// write streams body into a private temporary file beside the destination, verifies the checksum,
// and renames the file over the destination. Any failure removes the temporary file.
func (f *httpResponseFile) write(body io.Reader) (int64, error) {
	tmp, err := os.CreateTemp(filepath.Dir(f.path), httpResponseFilePattern)
	if err != nil {
		return 0, f.fileError(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	written, err := f.copyVerified(tmp, body)
	if err != nil {
		return written, err
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return written, f.fileError(err)
	}
	committed = true
	return written, nil
}

// copyVerified copies body into tmp through the checksum hash, closes tmp, and compares digests.
func (f *httpResponseFile) copyVerified(tmp *os.File, body io.Reader) (int64, error) {
	if err := tmp.Chmod(httpResponseFileMode); err != nil {
		return 0, f.fileError(err)
	}
	var digest hash.Hash
	var writer io.Writer = tmp
	if f.checksum != nil {
		digest, _ = hashfile.NewHash(f.checksum.Algorithm)
		writer = io.MultiWriter(tmp, digest)
	}
	reader := &trackedReader{r: body}
	written, err := io.Copy(writer, reader)
	if err != nil {
		if reader.err != nil {
			return written, &httpError{transport: true, cause: reader.err}
		}
		return written, f.fileError(err)
	}
	if err := tmp.Close(); err != nil {
		return written, f.fileError(err)
	}
	if digest != nil {
		if actual := hex.EncodeToString(digest.Sum(nil)); actual != f.checksum.Hex {
			return written, &httpError{reason: reasonChecksum, expected: f.checksum.String(), actual: f.checksum.Algorithm + ":" + actual}
		}
	}
	return written, nil
}

func (f *httpResponseFile) fileError(cause error) error {
	return errUtils.Build(errUtils.ErrHTTPStepResponseFileInvalid).
		WithCause(cause).
		WithExplanationf("Cannot write the response to %s.", f.path).
		WithContext("response_file", f.path).
		Err()
}

// httpCheckEnabled reports whether an unsuccessful outcome fails the step (the default).
func httpCheckEnabled(step *schema.WorkflowStep) bool {
	return step.Check == nil || *step.Check
}

// httpProbeResult turns the final outcome of a `check: false` step into a result. A response that
// fails `expect` returns as it arrived. A transport failure returns status_code 0, and an oversized
// body or checksum mismatch returns the real status; both carry `error` metadata. Other failures,
// such as a response_file that cannot be written, return nil and still fail the step.
func httpProbeResult(outcome httpOutcome) *StepResult {
	var httpErr *httpError
	if !errors.As(outcome.err, &httpErr) {
		return nil
	}
	result := outcome.result
	if httpErr.transport || result == nil {
		result = NewStepResult("").WithMetadata(metaStatusCode, 0)
	}
	if httpErr.transport || httpErr.reason == reasonTooLarge || httpErr.reason == reasonChecksum {
		result.WithMetadata(metaError, httpErr.Error())
	}
	return result.WithMetadata(metaAttempts, outcome.attempts).
		WithMetadata(metaDuration, outcome.duration.String())
}

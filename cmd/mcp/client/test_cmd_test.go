package client

import (
	"bytes"
	"context"
	"errors"
	stdio "io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// ansiEscapeRE matches CSI-style ANSI escape sequences (`\x1b[…m`).
// The UI formatter wraps text in style codes for color, which split
// otherwise-contiguous strings across multiple escape blocks on CI
// (where TrueColor is enabled). Tests that assert on the visible
// content of captured stderr must strip these before searching.
var ansiEscapeRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// stripANSI returns s with all CSI ANSI escape sequences removed.
// Used by tests so substring searches survive the formatter inserting
// color codes mid-string (e.g. "Error: ...on\x1b[0m\x1b[97m /tmp/...").
func stripANSI(s string) string {
	return ansiEscapeRE.ReplaceAllString(s, "")
}

// uiCaptureStreams implements iolib.Streams with in-memory buffers so tests
// can assert on the bytes ui.Success/Error/Errorf produces.
type uiCaptureStreams struct {
	stdin  stdio.Reader
	stdout stdio.Writer
	stderr stdio.Writer
}

func (s *uiCaptureStreams) Input() stdio.Reader     { return s.stdin }
func (s *uiCaptureStreams) Output() stdio.Writer    { return s.stdout }
func (s *uiCaptureStreams) Error() stdio.Writer     { return s.stderr }
func (s *uiCaptureStreams) RawOutput() stdio.Writer { return s.stdout }
func (s *uiCaptureStreams) RawError() stdio.Writer  { return s.stderr }

// setupCapturedUI wires ui.* into in-memory buffers so the test can read
// exactly what ui.Errorf / ui.Success printed. Returns the stderr buffer
// the caller asserts against. Cleanup restores the global formatter so
// other tests in this package don't see a leaked one.
func setupCapturedUI(t *testing.T) *bytes.Buffer {
	t.Helper()
	stderr := &bytes.Buffer{}
	streams := &uiCaptureStreams{
		stdin:  &bytes.Buffer{},
		stdout: &bytes.Buffer{},
		stderr: stderr,
	}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	t.Cleanup(func() {
		ui.Reset()
	})
	return stderr
}

func TestPrintTestResult_AllSuccess(t *testing.T) {
	result := &mcpclient.TestResult{
		ServerStarted: true,
		Initialized:   true,
		ToolCount:     5,
		PingOK:        true,
	}
	// Should not panic — printTestResult only calls ui.Success/Warning/Error.
	assert.NotPanics(t, func() {
		printTestResult(result)
	})
}

func TestPrintTestResult_FailedStart(t *testing.T) {
	result := &mcpclient.TestResult{
		ServerStarted: false,
	}
	assert.NotPanics(t, func() {
		printTestResult(result)
	})
}

func TestPrintTestResult_StartedButNoTools(t *testing.T) {
	result := &mcpclient.TestResult{
		ServerStarted: true,
		Initialized:   true,
		ToolCount:     0,
		PingOK:        false,
	}
	assert.NotPanics(t, func() {
		printTestResult(result)
	})
}

// TestPrintTestResult_SurfacesUnderlyingError covers the `result.Error != nil`
// branch added in response to CodeRabbit feedback. Before this branch was
// added, `printTestResult` told the user WHICH stage failed but never WHY —
// users saw `✗ Server failed to start` with no actionable context. The new
// `ui.Errorf("Error: %v", result.Error)` line surfaces the underlying error.
//
// This is a behavioral test, not a "doesn't panic" check: it wires ui.*
// to an in-memory buffer and asserts the exact failure message reaches
// stderr. That is the only assertion that proves the new branch actually
// improves user-facing diagnostics — a NotPanics-only test would still
// pass if the branch was deleted.
func TestPrintTestResult_SurfacesUnderlyingError(t *testing.T) {
	stderr := setupCapturedUI(t)

	const failureMessage = "connection refused on /tmp/mcp.sock"
	result := &mcpclient.TestResult{
		ServerStarted: false,
		Error:         errors.New(failureMessage),
	}
	printTestResult(result)

	// Strip ANSI escapes before asserting — the UI formatter wraps
	// styled text in color codes that can split a single logical
	// message across multiple escape blocks (especially on CI with
	// TrueColor on), which breaks naive substring searches.
	captured := stripANSI(stderr.String())
	assert.Contains(t, captured, failureMessage,
		"printTestResult MUST surface result.Error to stderr (the regression CodeRabbit flagged was the message being swallowed); got stderr (ANSI-stripped):\n%s",
		captured)
	// The "Error:" prefix is the contract the call site sets ("Error: %v").
	// Pinning it confirms the new ui.Errorf line is responsible — not some
	// other accidental path that happens to mention the string.
	assert.Contains(t, captured, "Error:",
		"the failure surface must use the explicit `Error:` prefix so users can distinguish it from the ✗ status markers; got (ANSI-stripped):\n%s",
		captured)
}

// TestPrintTestResult_OmitsErrorPrefixWhenSuccessful is the negative-path
// guard: when result.Error is nil, the "Error:" line must not appear in
// stderr. Without this test, a future "always print Error: <nil>" regression
// would pass the previous test.
func TestPrintTestResult_OmitsErrorPrefixWhenSuccessful(t *testing.T) {
	stderr := setupCapturedUI(t)

	printTestResult(&mcpclient.TestResult{
		ServerStarted: true,
		Initialized:   true,
		ToolCount:     5,
		PingOK:        true,
	})

	// Strip ANSI escapes for the same reason as the positive test.
	captured := stripANSI(stderr.String())
	assert.NotContains(t, captured, "Error:",
		"printTestResult MUST NOT print an Error: line when result.Error is nil; got stderr (ANSI-stripped):\n%s",
		captured)
}

// TestTestCmd_Registration is the basic shape guard.
func TestTestCmd_Registration(t *testing.T) {
	assert.Equal(t, "test <name>", testCmd.Use)
	assert.NotEmpty(t, testCmd.Short)
	assert.NotEmpty(t, testCmd.Long)
	assert.NotNil(t, testCmd.RunE)
}

// TestExecuteMCPTest_FailsWithSilentExitCode verifies a failed connectivity test makes the
// command exit non-zero, so `atmos mcp test` works as a CI gate. The error is silent:
// printTestResult already showed the failure, so main.go must not render it a second time.
func TestExecuteMCPTest_FailsWithSilentExitCode(t *testing.T) {
	isolateUserDirs(t)
	tempDir := t.TempDir()
	atmosYAML := `
mcp:
  servers:
    broken:
      command: "nonexistent-binary-that-does-not-exist-xyz"
      description: "intentionally invalid command for testing the failure path"
`
	require.NoError(t,
		os.WriteFile(filepath.Join(tempDir, "atmos.yaml"), []byte(atmosYAML), 0o644))
	t.Chdir(tempDir)

	cmd := newTestCobraCmdForMCPTest(t)
	err := executeMCPTest(cmd, []string{"broken"})
	require.Error(t, err)

	var exitErr errUtils.ExitCodeError
	require.True(t, errors.As(err, &exitErr), "expected an ExitCodeError, got %T", err)
	assert.Equal(t, 1, exitErr.Code)
	assert.True(t, exitErr.Silent, "the failure was already printed; the error must not be rendered again")
	assert.Equal(t, 1, errUtils.GetExitCode(err))
}

func TestTestResultError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		result  *mcpclient.TestResult
		wantErr bool
	}{
		{"all checks passed", &mcpclient.TestResult{ServerStarted: true, Initialized: true, ToolCount: 2, PingOK: true}, false},
		{"passed with no tools", &mcpclient.TestResult{ServerStarted: true, Initialized: true, PingOK: true}, false},
		{"start failed", &mcpclient.TestResult{Error: errors.New("boom")}, true},
		{"ping failed", &mcpclient.TestResult{ServerStarted: true, Initialized: true, Error: errors.New("timeout")}, true},
		{"ping not ok without error", &mcpclient.TestResult{ServerStarted: true}, true},
		{"nil result", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := testResultError(tt.result)
			if !tt.wantErr {
				assert.NoError(t, err)
				return
			}
			var exitErr errUtils.ExitCodeError
			require.True(t, errors.As(err, &exitErr))
			assert.Equal(t, 1, exitErr.Code)
			assert.True(t, exitErr.Silent)
		})
	}
}

// newTestCobraCmdForMCPTest builds a cobra command with the minimal
// surface executeMCPTest needs (no flags — it doesn't parse any —
// just the args validator and a context). Keeps the test isolated
// from the production init() side effects.
func newTestCobraCmdForMCPTest(t *testing.T) *cobra.Command {
	t.Helper()
	return &cobra.Command{
		Use:  "test <name>",
		Args: cobra.ExactArgs(1),
	}
}

// TestRestartServer_ReportsStop verifies `atmos mcp restart` reports success only when the server
// confirmed that it stopped.
func TestRestartServer_ReportsStop(t *testing.T) {
	tests := []struct {
		name    string
		onClose func(http.ResponseWriter, *http.Request) // Answers the request that closes the session.
		wantErr error
	}{
		{name: "confirmed stop"},
		{
			name: "connection dropped on close",
			onClose: func(http.ResponseWriter, *http.Request) {
				panic(http.ErrAbortHandler)
			},
			wantErr: errUtils.ErrMCPServerStopUnconfirmed,
		},
		{
			name:    "close rejected",
			onClose: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
			wantErr: errUtils.ErrMCPServerStopUnconfirmed,
		},
		{
			name:    "close not answered",
			onClose: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
			wantErr: errUtils.ErrMCPServerStopUnconfirmed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr := setupCapturedUI(t)
			mcpServer := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "demo", Version: "1"}, nil)
			handler := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return mcpServer }, nil)
			var closed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					closed.Store(true)
					if tt.onClose != nil {
						tt.onClose(w, r)
						return
					}
				}
				handler.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			mgr, err := mcpclient.NewManager(map[string]schema.MCPServerConfig{"demo": {Type: schema.MCPTransportHTTP, URL: server.URL}})
			require.NoError(t, err)

			err = restartServer(context.Background(), mgr, "demo")
			output := stripANSI(stderr.String())
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.NotContains(t, output, "Restarted", "an unconfirmed stop is not a clean restart")
				return
			}
			require.NoError(t, err)
			assert.Contains(t, output, "Restarted MCP server")
			assert.True(t, closed.Load(), "the server was stopped")
		})
	}
}

// TestRestartServer_FailedListingStopsServer verifies `atmos mcp restart` closes a server that connected but
// did not list its tools before the command ends, and warns when the server does not confirm the close.
func TestRestartServer_FailedListingStopsServer(t *testing.T) {
	for status, wantWarning := range map[int]bool{http.StatusNoContent: false, http.StatusInternalServerError: true} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			setupCapturedUI(t)
			var logs bytes.Buffer
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			mcpServer := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "demo", Version: "1"}, nil)
			handler := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return mcpServer }, nil)
			var closed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := stdio.ReadAll(r.Body)
				switch {
				case r.Method == http.MethodDelete:
					// The command must wait for a server that takes a moment to close the session.
					time.Sleep(200 * time.Millisecond)
					closed.Store(true)
					w.WriteHeader(status)
				case bytes.Contains(body, []byte(`"tools/list"`)):
					w.WriteHeader(http.StatusInternalServerError)
				default:
					r.Body = stdio.NopCloser(bytes.NewReader(body))
					handler.ServeHTTP(w, r)
				}
			}))
			t.Cleanup(server.Close)
			mgr, err := mcpclient.NewManager(map[string]schema.MCPServerConfig{"demo": {Type: schema.MCPTransportHTTP, URL: server.URL}})
			require.NoError(t, err)

			require.ErrorIs(t, restartServer(context.Background(), mgr, "demo"), errUtils.ErrMCPServerToolListFailed)
			assert.True(t, closed.Load(), "the session was closed before the command ended")
			assert.Equal(t, wantWarning, strings.Contains(logs.String(), "keep its session open"), logs.String())
		})
	}
}

// TestRestartServer_FailedStart verifies a server that does not start is an error.
func TestRestartServer_FailedStart(t *testing.T) {
	stderr := setupCapturedUI(t)
	mgr, err := mcpclient.NewManager(map[string]schema.MCPServerConfig{"demo": {Command: "nonexistent-binary-that-does-not-exist-xyz"}})
	require.NoError(t, err)

	require.ErrorIs(t, restartServer(context.Background(), mgr, "demo"), errUtils.ErrMCPServerStartFailed)
	assert.NotContains(t, stripANSI(stderr.String()), "Restarted")
}

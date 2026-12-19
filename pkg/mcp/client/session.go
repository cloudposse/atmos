package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/version"
)

// SessionStatus represents the state of an MCP client session.
type SessionStatus string

const (
	// StatusStopped indicates the session is not running.
	StatusStopped SessionStatus = "stopped"
	// StatusStarting indicates the session is being initialized.
	StatusStarting SessionStatus = "starting"
	// StatusRunning indicates the session is connected and ready.
	StatusRunning SessionStatus = "running"
	// StatusError indicates the session failed to start or lost connection.
	StatusError SessionStatus = "error"
)

// Session wraps an MCP client connection to an external server.
type Session struct {
	name           string
	config         *ParsedConfig
	client         *mcpsdk.Client
	session        *mcpsdk.ClientSession
	conn           mcpsdk.Connection   // Transport connection under session, closed if Close is stuck.
	httpTransport  *headerRoundTripper // HTTP requests of session, nil for a stdio server.
	tools          []*mcpsdk.Tool
	status         SessionStatus
	lastError      error
	suppressStderr bool
	mu             sync.RWMutex
}

// SetSuppressStderr controls whether subprocess stderr is forwarded to os.Stderr.
// When true, MCP server log output is suppressed (used during AI commands).
func (s *Session) SetSuppressStderr(suppress bool) {
	s.suppressStderr = suppress
}

// NewSession creates a new session in stopped state.
func NewSession(config *ParsedConfig) *Session {
	return &Session{
		name:   config.Name,
		config: config,
		status: StatusStopped,
	}
}

// Name returns the server name.
func (s *Session) Name() string {
	return s.name
}

// Config returns the parsed configuration.
func (s *Session) Config() *ParsedConfig {
	return s.config
}

// Status returns the current session status.
func (s *Session) Status() SessionStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// LastError returns the last error that occurred.
func (s *Session) LastError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastError
}

// Tools returns the cached list of tools from the MCP server.
//
// The returned slice is a defensive copy of the cache. Callers can freely
// reorder, append, or nil out entries without affecting the next Tools()
// call or other consumers. The pointers themselves are NOT cloned —
// mutating an *mcpsdk.Tool's fields is still observable across calls.
func (s *Session) Tools() []*mcpsdk.Tool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.tools == nil {
		return nil
	}
	return append([]*mcpsdk.Tool(nil), s.tools...)
}

const logFieldName = "name"

// Start connects to the external MCP server subprocess.
// StartOptions (e.g., WithAuthManager) can modify the subprocess environment.
func (s *Session) Start(ctx context.Context, opts ...StartOption) error {
	defer perf.Track(nil, "mcp.client.Session.Start")()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.status == StatusRunning {
		return nil
	}

	// An earlier stop was not confirmed. Confirm it first: the new session replaces the old one, and
	// then nothing could stop the old one anymore.
	if s.session != nil {
		if err := s.stopLocked(); errors.Is(err, errUtils.ErrMCPServerStopUnconfirmed) {
			return fmt.Errorf("%w: %s: %w", errUtils.ErrMCPServerStartFailed, s.name, err)
		}
	}

	s.status = StatusStarting
	log.Debug("Starting MCP server", logFieldName, s.name, "command", s.config.Command)

	// One timeout covers the whole start: credential resolution, handshake and tool listing.
	// runWithin bounds credential resolution even when an identity step does not honor its
	// context.
	startCtx, cancel := context.WithTimeout(ctx, s.requestTimeout())
	defer cancel()
	env, err := runWithin(startCtx, func() ([]string, error) {
		return prepareEnv(startCtx, s.config, opts)
	})
	if err != nil {
		s.status = StatusError
		s.lastError = err
		return fmt.Errorf("%w: %s: %w", errUtils.ErrMCPServerStartFailed, s.name, err)
	}

	if err := s.connectAndDiscover(startCtx, env); err != nil {
		return err
	}

	log.Debug("MCP server started", logFieldName, s.name, "tools", len(s.tools))
	return nil
}

// prepareEnv builds the subprocess environment with optional auth credential injection.
// Returns an error if any start option fails (e.g., auth credential resolution).
func prepareEnv(ctx context.Context, config *ParsedConfig, opts []StartOption) ([]string, error) {
	env := buildEnv(config.Env)
	for _, opt := range opts {
		var err error
		env, err = opt(ctx, config, env)
		if err != nil {
			return nil, fmt.Errorf("auth setup failed for %q: %w", config.Name, err)
		}
	}
	return env, nil
}

// connectAndDiscover spawns the MCP server, performs the handshake, and lists tools.
//
// The handshake and the tool listing are limited by ctx, which carries what is left of the
// server's start timeout. The subprocess is not tied to ctx: callers start servers under a
// short-lived context and call their tools later, so the process lives until Stop closes the
// session.
func (s *Session) connectAndDiscover(ctx context.Context, env []string) error {
	s.client = mcpsdk.NewClient(&mcpsdk.Implementation{
		Name:    "atmos",
		Version: version.Version,
	}, nil)

	transport := &recordingTransport{Transport: s.buildTransport(context.WithoutCancel(ctx), env)}
	return s.handshakeAndListTools(ctx, transport)
}

// handshakeAndListTools connects through transport and lists the server's tools, both within
// ctx. Start holds the session lock while this runs, so neither step may outlast ctx: a stdio
// write to a server that stopped reading does not honor its context once it started, so the
// listing runs under runWithin and a failed start closes the connection, which ends the stuck
// write and stops a stdio child.
func (s *Session) handshakeAndListTools(ctx context.Context, transport *recordingTransport) error {
	session, err := connectWithin(ctx, s.client, transport)
	if err != nil {
		s.status = StatusError
		s.lastError = fmt.Errorf("%w: %s: %w", errUtils.ErrMCPServerStartFailed, s.name, err)
		return s.lastError
	}
	conn := transport.connection()

	toolsResult, err := runWithin(ctx, func() (*mcpsdk.ListToolsResult, error) {
		return session.ListTools(ctx, nil)
	})
	if err != nil {
		s.status = StatusError
		s.lastError = fmt.Errorf("%w: %s: %w", errUtils.ErrMCPServerToolListFailed, s.name, err)
		// Close in the background: closing an unresponsive HTTP server's session can block
		// past the timeout that just expired, and a stuck listing holds the session open until
		// closeSession closes the connection under it.
		go func() { _ = closeSession(session, conn, stopGrace) }()
		return s.lastError
	}

	s.session = session
	s.conn = conn
	s.tools = toolsResult.Tools
	s.status = StatusRunning
	s.lastError = nil
	return nil
}

// connectResult carries the outcome of a Connect call made in a goroutine.
type connectResult struct {
	session *mcpsdk.ClientSession
	err     error
}

// connectWithin runs the MCP handshake and returns when it finishes or when ctx is done,
// whichever comes first. The SDK cleans up a failed handshake by closing the connection,
// which for an unresponsive HTTP server can block well past the deadline; that cleanup
// continues in the background so the timeout is honored. A session that connects after
// the deadline is closed.
//
// The SDK does not close the connection on every failure (an unsupported protocol version
// returns with the connection open). The transport is not tied to the caller's context, so
// a stdio child would outlive the failed start; the connection is therefore recorded and
// closed whenever the handshake fails, also after the deadline.
func connectWithin(ctx context.Context, client *mcpsdk.Client, transport *recordingTransport) (*mcpsdk.ClientSession, error) {
	done := make(chan connectResult, 1)
	go func() {
		session, err := client.Connect(ctx, transport, nil)
		if err != nil {
			// Closing a connection the SDK already closed is a harmless no-op.
			go transport.closeConnection()
		}
		done <- connectResult{session: session, err: err}
	}()
	select {
	case result := <-done:
		return result.session, result.err
	case <-ctx.Done():
		// A handshake stuck writing to a server that stopped reading does not return at the
		// deadline. Closing the connection makes that write fail and stops a stdio child.
		go transport.closeConnection()
		go func() {
			if late := <-done; late.session != nil {
				_ = late.session.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// recordingTransport wraps a transport and keeps the connection it opens, so a failed
// handshake can close it.
type recordingTransport struct {
	mcpsdk.Transport

	mu   sync.Mutex
	conn mcpsdk.Connection
}

// Connect opens the connection through the wrapped transport and records it.
func (t *recordingTransport) Connect(ctx context.Context) (mcpsdk.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err == nil {
		t.mu.Lock()
		t.conn = conn
		t.mu.Unlock()
	}
	return conn, err
}

// connection returns the recorded connection, or nil when none was opened.
func (t *recordingTransport) connection() mcpsdk.Connection {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.conn
}

// closeConnection closes the recorded connection, if any. For a stdio server this closes
// its stdin and, if it does not exit, terminates it.
func (t *recordingTransport) closeConnection() {
	if conn := t.connection(); conn != nil {
		_ = conn.Close()
	}
}

func (s *Session) buildTransport(ctx context.Context, env []string) mcpsdk.Transport {
	if s.config.Type == schema.MCPTransportHTTP {
		s.httpTransport = newHeaderRoundTripper(s.config.Headers)
		return &mcpsdk.StreamableClientTransport{
			Endpoint:   s.config.URL,
			HTTPClient: &http.Client{Transport: s.httpTransport},
		}
	}

	// Resolve the command using the subprocess environment PATH, not the parent process PATH.
	// This is necessary because toolchain binaries (uvx, npx) may only exist in the
	// toolchain PATH prepended by WithToolchain, not in the system PATH.
	command := resolveCommandInEnv(s.config.Command, env)
	cmd := exec.CommandContext(ctx, command, s.config.Args...)
	cmd.Env = env
	if !s.suppressStderr {
		cmd.Stderr = os.Stderr
	}
	return &mcpsdk.CommandTransport{Command: cmd, TerminateDuration: stdioTerminateGrace}
}

// closeRequestTimeout bounds the DELETE request that closing an HTTP session sends. The SDK
// sends it without a deadline and cancels the session's other requests only after it returns,
// so a server that never answers would keep the close, and every goroutine waiting on it,
// blocked for good: the session of a failed start is closed in the background and never
// stored, so Stop cannot reach it either.
const closeRequestTimeout = stopGrace

// mcpSessionIDHeader names the session in the requests to an HTTP server.
const mcpSessionIDHeader = "Mcp-Session-Id"

// headerRoundTripper sends the requests to an HTTP server: it adds the configured headers to every
// request, and it bounds and checks the DELETE request that closes the session. It sets no other
// timeout, which would cut the long-lived event stream.
type headerRoundTripper struct {
	headers map[string]string
	base    http.RoundTripper

	mu          sync.Mutex
	unconfirmed *http.Request // The last DELETE request, when the server did not confirm it.
}

// newHeaderRoundTripper returns the round tripper for a server with the configured headers.
func newHeaderRoundTripper(headers map[string]string) *headerRoundTripper {
	return &headerRoundTripper{headers: headers, base: http.DefaultTransport}
}

// RoundTrip sends a request with the configured headers.
func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodDelete {
		return h.deleteSession(req)
	}
	return h.base.RoundTrip(h.withHeaders(req.Context(), req))
}

// withHeaders returns a copy of req with ctx and the configured headers.
func (h *headerRoundTripper) withHeaders(ctx context.Context, req *http.Request) *http.Request {
	cloned := req.Clone(ctx)
	for k, v := range h.headers {
		cloned.Header.Set(k, v)
	}
	return cloned
}

// deleteSession sends the DELETE request that closes the session. The SDK reports only transport
// errors, so a rejected request is turned into an error here. An unconfirmed request is kept for
// retryDelete.
func (h *headerRoundTripper) deleteSession(req *http.Request) (*http.Response, error) {
	if req.Header.Get(mcpSessionIDHeader) == "" {
		// The server did not create a session, so there is nothing to delete. The SDK asks anyway.
		return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
	}

	ctx, cancel := context.WithTimeout(req.Context(), closeRequestTimeout)
	resp, err := h.base.RoundTrip(h.withHeaders(ctx, req))
	if err == nil && !confirmsDelete(resp.StatusCode) {
		_ = resp.Body.Close()
		err = fmt.Errorf("%w: it answered the closing request with HTTP status %d", errUtils.ErrMCPServerStopUnconfirmed, resp.StatusCode)
	} else if err != nil {
		err = fmt.Errorf("%w: %w", errUtils.ErrMCPServerStopUnconfirmed, err)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		cancel()
		h.unconfirmed = req
		return nil, err
	}
	h.unconfirmed = nil
	resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// confirmsDelete reports whether status means that the server does not keep the session because of a
// failure: it deleted the session, does not know it, or does not let clients delete sessions (405).
// The HTTP client follows redirects.
func confirmsDelete(status int) bool {
	return status < http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusMethodNotAllowed
}

// retryDelete sends an unconfirmed DELETE request again. It reports whether there was one. The SDK
// sends the request only once and returns the same error from every later close.
func (h *headerRoundTripper) retryDelete() (bool, error) {
	if h == nil {
		return false, nil
	}
	h.mu.Lock()
	req := h.unconfirmed
	h.mu.Unlock()
	if req == nil {
		return false, nil
	}

	// The SDK canceled the context of the closed session.
	resp, err := (&http.Client{Transport: h}).Do(req.Clone(context.WithoutCancel(req.Context())))
	if err != nil {
		return true, err
	}
	return true, resp.Body.Close()
}

// cancelOnClose releases a request's timeout once its response body is closed. A body that is
// never closed is released when the timeout expires.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

// Stop gracefully shuts down the MCP server subprocess. When the server does not confirm the close in
// time, it returns ErrMCPServerStopUnconfirmed and the session is in StatusError, not StatusStopped: the
// server may still run. The session is kept then, so a later Stop or Start closes it again.
func (s *Session) Stop() error {
	defer perf.Track(nil, "mcp.client.Session.Stop")()
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.stopLocked()
}

// isOpen reports whether the session is connected, or was not confirmed to be closed.
func (s *Session) isOpen() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.session != nil
}

// stopLocked implements Stop. The caller holds the lock.
func (s *Session) stopLocked() error {
	if s.session == nil {
		s.status = StatusStopped
		return nil
	}

	log.Debug("Stopping MCP server", logFieldName, s.name)
	retried, err := s.httpTransport.retryDelete()
	if !retried {
		err = closeSession(s.session, s.conn, stopGrace)
	}
	s.tools = nil
	if errors.Is(err, errUtils.ErrMCPServerStopUnconfirmed) {
		s.status = StatusError
		s.lastError = err
		return err
	}
	s.session = nil
	s.conn = nil
	s.httpTransport = nil
	s.client = nil
	s.status = StatusStopped
	return err
}

// stopGrace is how long Stop waits for the SDK to close a session gracefully before it closes
// the transport connection under it, and again before it gives up.
const stopGrace = 2 * time.Second

// stdioTerminateGrace is how long closing a stdio connection waits for the server to exit after
// its stdin is closed, and again after SIGTERM, before it kills the server. The SDK default
// (5s) exceeds Stop's budget, so a server that ignores stdin EOF would outlive Stop and, when
// Atmos exits right after, keep running. Two waits stay below stopGrace, so the server is
// killed before Stop returns, also when the connection is closed only after the first grace.
const stdioTerminateGrace = stopGrace / 4

// requestGrace is how long a request whose deadline passed may still take to return. The SDK
// returns promptly once the context is done, after telling the server to cancel the request;
// waiting for that keeps the server from running a canceled request. Only a request stuck
// writing to a server that stopped reading takes longer, and it is abandoned.
const requestGrace = time.Second

// closeSession closes cs. The SDK closes the transport only after every in-flight request
// finishes, so a request stuck writing to a server that stopped reading would block the close
// forever. When the graceful close does not finish within grace, the transport connection
// is closed directly: the stuck write then fails and the session close completes. For a stdio
// server, closing the connection closes its stdin and terminates it if it does not exit. Stop
// never waits longer than twice grace.
func closeSession(cs *mcpsdk.ClientSession, conn mcpsdk.Connection, grace time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- cs.Close() }()
	select {
	case err := <-done:
		return err
	case <-time.After(grace):
	}
	if conn != nil {
		// Closing can block too (an HTTP connection sends a DELETE request), so it runs in
		// the background.
		go func() { _ = conn.Close() }()
	}
	select {
	case err := <-done:
		return err
	case <-time.After(grace):
		return errUtils.ErrMCPServerStopUnconfirmed
	}
}

// CallTool calls a tool on the MCP server. When the call ends without a result because its time is
// up or it was canceled, the error is ErrMCPToolResultUnknown: the server may have received the
// request, or may still receive it, so the caller cannot tell whether the tool ran.
func (s *Session) CallTool(ctx context.Context, toolName string, args map[string]any) (*mcpsdk.CallToolResult, error) {
	defer perf.Track(nil, "mcp.client.Session.CallTool")()

	session, err := s.runningSession()
	if err != nil {
		return nil, err
	}

	callCtx, cancel := context.WithTimeout(ctx, s.requestTimeout())
	defer cancel()
	result, err := runWithin(callCtx, func() (*mcpsdk.CallToolResult, error) {
		return session.CallTool(callCtx, &mcpsdk.CallToolParams{
			Name:      toolName,
			Arguments: args,
		})
	})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrMCPToolResultUnknown, err)
	}
	return result, err
}

// Ping checks connectivity to the MCP server.
func (s *Session) Ping(ctx context.Context) error {
	defer perf.Track(nil, "mcp.client.Session.Ping")()

	session, err := s.runningSession()
	if err != nil {
		return err
	}

	pingCtx, cancel := context.WithTimeout(ctx, s.requestTimeout())
	defer cancel()
	_, err = runWithin(pingCtx, func() (struct{}, error) {
		return struct{}{}, session.Ping(pingCtx, nil)
	})
	return err
}

// runningSession returns the connected session, or ErrMCPServerNotRunning. The lock is held
// only to read the session: a request in flight must not block Stop, which closes the
// connection and so also ends a request stuck writing to a server that stopped reading.
func (s *Session) runningSession() (*mcpsdk.ClientSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.status != StatusRunning || s.session == nil {
		return nil, fmt.Errorf("%w: %s", errUtils.ErrMCPServerNotRunning, s.name)
	}
	return s.session, nil
}

// runWithin runs fn and returns its result, or ctx's error when fn has not returned
// requestGrace after ctx is done. The SDK checks the context before writing a request but
// not during the write, so a server that stops reading its input would otherwise block the
// caller past the request timeout. Such a request is left to finish in the background; it
// ends when the server reads or the session closes.
func runWithin[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := fn()
		done <- result{value: value, err: err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
	}
	select {
	case r := <-done:
		return r.value, r.err
	case <-time.After(requestGrace):
		var zero T
		return zero, ctx.Err()
	}
}

// requestTimeout returns the server's configured timeout, or the default when none is set.
// It limits the start handshake and each request (tool call, ping); a shorter deadline
// already on the caller's context still applies.
func (s *Session) requestTimeout() time.Duration {
	if s.config == nil || s.config.Timeout <= 0 {
		return defaultTimeout
	}
	return s.config.Timeout
}

// StartOption is a function that modifies the subprocess environment before starting.
type StartOption func(ctx context.Context, config *ParsedConfig, env []string) ([]string, error)

// WithAuthManager returns a StartOption that injects auth credentials when
// the server has identity configured.
//
// If authMgr also implements PerServerAuthProvider, ForServer is called first
// to obtain a server-scoped AuthEnvProvider. This allows the auth manager to
// be (re)constructed per-server with the server's `env:` block applied — so
// ATMOS_PROFILE, ATMOS_CLI_CONFIG_PATH, etc. influence identity resolution.
func WithAuthManager(authMgr AuthEnvProvider) StartOption {
	return func(ctx context.Context, config *ParsedConfig, env []string) ([]string, error) {
		if config.Identity == "" {
			return env, nil
		}
		if authMgr == nil {
			return nil, fmt.Errorf("%w: server `%s`, identity `%s`", errUtils.ErrMCPServerAuthUnavailable, config.Name, config.Identity)
		}

		provider := authMgr
		if perServer, ok := authMgr.(PerServerAuthProvider); ok {
			scoped, err := perServer.ForServer(ctx, config)
			if err != nil {
				// ForServer returns errors already wrapped (pkg/auth wraps with
				// ErrAuthManager). prepareEnv adds "auth setup failed for X" and
				// Session.Start adds ErrMCPServerStartFailed + the server name,
				// so further wrapping here would only duplicate context.
				return nil, err
			}
			if scoped == nil {
				return nil, fmt.Errorf("%w: server `%s`, identity `%s`", errUtils.ErrMCPServerAuthUnavailable, config.Name, config.Identity)
			}
			provider = scoped
		}

		log.Debug("Injecting auth credentials for MCP server",
			logFieldName, config.Name, "identity", config.Identity)
		return provider.PrepareShellEnvironment(ctx, config.Identity, env)
	}
}

// AuthEnvProvider is the subset of auth.AuthManager needed for MCP credential injection.
type AuthEnvProvider interface {
	PrepareShellEnvironment(ctx context.Context, identityName string, currentEnv []string) ([]string, error)
}

// PerServerAuthProvider is an optional extension of AuthEnvProvider that
// returns a new AuthEnvProvider scoped to a specific server's configuration.
//
// Implementations should apply the server's `env:` block (specifically ATMOS_*
// variables) before constructing the underlying auth manager so that
// ATMOS_PROFILE, ATMOS_CLI_CONFIG_PATH, ATMOS_BASE_PATH, etc. influence atmos
// config loading and identity resolution.
//
// See ApplyAtmosEnvOverrides for the recommended env-application helper.
type PerServerAuthProvider interface {
	ForServer(ctx context.Context, config *ParsedConfig) (AuthEnvProvider, error)
}

// ToolchainResolver resolves command binary paths and provides toolchain PATH.
type ToolchainResolver interface {
	Resolve(command string) string
	EnvVars() []string
}

// WithToolchain returns a StartOption that resolves the MCP server command
// binary via the Atmos toolchain and prepends toolchain PATH to the subprocess
// environment. This ensures prerequisites like uvx/npx are available even if
// not on the system PATH.
func WithToolchain(resolver ToolchainResolver) StartOption {
	return func(_ context.Context, config *ParsedConfig, env []string) ([]string, error) {
		if resolver == nil {
			return env, nil
		}

		// Resolve the command binary (auto-installs if managed by toolchain).
		resolved := resolver.Resolve(config.Command)
		if resolved != config.Command {
			log.Debug("Resolved MCP server command via toolchain",
				logFieldName, config.Name,
				"original", config.Command,
				"resolved", resolved)
			config.Command = resolved
		}

		// Prepend toolchain PATH so the subprocess can find toolchain binaries.
		toolchainEnv := resolver.EnvVars()
		if len(toolchainEnv) > 0 {
			env = append(env, toolchainEnv...)
		}

		return env, nil
	}
}

// resolveCommandInEnv looks up a command using the PATH from the given env list.
// On Windows, also probes PATHEXT extensions (.exe, .cmd, etc.).
// If the command is already absolute or not found, it returns the original.
func resolveCommandInEnv(command string, env []string) string {
	// Absolute paths and relative paths with separators (./server, bin/server)
	// are returned as-is — only bare command names are searched in PATH.
	if filepath.IsAbs(command) || strings.ContainsAny(command, "/\\") {
		return command
	}

	envPATH, envPATHEXT := extractEnvVars(env)
	if envPATH == "" {
		return command
	}

	extensions := buildExtensions(envPATHEXT)

	// Search each PATH directory for the command (with extensions on Windows).
	for _, dir := range filepath.SplitList(envPATH) {
		if found := findExecutable(dir, command, extensions); found != "" {
			return found
		}
	}

	return command
}

// extractEnvVars extracts PATH and PATHEXT from an env list (last entry wins).
func extractEnvVars(env []string) (string, string) {
	var envPATH, envPATHEXT string
	for _, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			envPATH = e[len("PATH="):]
		} else if strings.HasPrefix(e, "PATHEXT=") {
			envPATHEXT = e[len("PATHEXT="):]
		}
	}
	return envPATH, envPATHEXT
}

// buildExtensions builds a list of file extensions to try when resolving commands.
// Always includes empty string (bare name) first, then PATHEXT entries.
func buildExtensions(pathext string) []string {
	extensions := []string{""}
	if pathext == "" {
		return extensions
	}
	for _, ext := range strings.Split(pathext, ";") {
		if ext != "" {
			extensions = append(extensions, ext)
		}
	}
	return extensions
}

// findExecutable checks a directory for a command with any of the given extensions.
func findExecutable(dir, command string, extensions []string) string {
	for _, ext := range extensions {
		candidate := filepath.Join(dir, command+ext)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// buildEnv creates the environment variable list for the subprocess.
// It starts with the current process environment and appends the configured vars.
func buildEnv(env map[string]string) []string {
	// auth.Environ leaves out the ATMOS_* overrides a scoped authentication still in progress
	// (possibly another server's stalled start) applied to the process, so they never reach
	// this server, and it does not wait for that authentication.
	result := auth.Environ()
	for k, v := range env {
		result = append(result, fmt.Sprintf("%s=%s", k, v))
	}
	return result
}

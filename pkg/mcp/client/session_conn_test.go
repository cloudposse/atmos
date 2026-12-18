package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/schema"
)

// rawPeerInit is an initialize result with a supported protocol version.
const rawPeerInit = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"raw","version":"1"}}`

// newRawPeer connects the server side of an in-memory transport pair and returns its
// connection. The transport is a synchronous pipe: a write blocks until the other side reads,
// as a write to a stdio server's full stdin does.
func newRawPeer(t *testing.T) (mcpsdk.Transport, mcpsdk.Connection) {
	t.Helper()
	clientTransport, serverTransport := mcpsdk.NewInMemoryTransports()
	conn, err := serverTransport.Connect(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return clientTransport, conn
}

// answerRequest reads messages until a request with the given method arrives, and answers it.
func answerRequest(ctx context.Context, conn mcpsdk.Connection, method, result string) error {
	for {
		msg, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		req, ok := msg.(*jsonrpc.Request)
		if !ok || req.Method != method {
			continue
		}
		return conn.Write(ctx, &jsonrpc.Response{ID: req.ID, Result: json.RawMessage(result)})
	}
}

// completeHandshake answers initialize and then reads until notifications/initialized
// arrives, so the client's handshake never waits on the peer. After it returns, the peer
// reads nothing more.
func completeHandshake(ctx context.Context, conn mcpsdk.Connection) error {
	if err := answerRequest(ctx, conn, "initialize", rawPeerInit); err != nil {
		return err
	}
	for {
		msg, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if req, ok := msg.(*jsonrpc.Request); ok && req.Method == "notifications/initialized" {
			return nil
		}
	}
}

// signalingTransport closes started when the client begins writing its first tools/call
// request, so a test knows the request is in flight before it acts.
type signalingTransport struct {
	mcpsdk.Transport
	started chan struct{}
	once    sync.Once
}

func newSignalingTransport(inner mcpsdk.Transport) *signalingTransport {
	return &signalingTransport{Transport: inner, started: make(chan struct{})}
}

func (t *signalingTransport) Connect(ctx context.Context) (mcpsdk.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &signalingConn{Connection: conn, transport: t}, nil
}

type signalingConn struct {
	mcpsdk.Connection
	transport *signalingTransport
}

func (c *signalingConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	if req, ok := msg.(*jsonrpc.Request); ok && req.Method == "tools/call" {
		c.transport.once.Do(func() { close(c.transport.started) })
	}
	return c.Connection.Write(ctx, msg)
}

// TestConnectWithin_UnsupportedProtocolClosesConnection verifies a handshake that fails on an
// unsupported protocol version closes the connection. The SDK returns that error without
// closing it, so a stdio child would otherwise keep running with nothing left to stop it.
func TestConnectWithin_UnsupportedProtocolClosesConnection(t *testing.T) {
	t.Parallel()

	clientTransport, peer := newRawPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	peerDone := make(chan error, 1)
	go func() {
		if err := answerRequest(ctx, peer, "initialize",
			`{"protocolVersion":"1900-01-01","capabilities":{},"serverInfo":{"name":"old","version":"1"}}`); err != nil {
			peerDone <- err
			return
		}
		// Block until the client closes its side: Read then fails.
		for {
			if _, err := peer.Read(ctx); err != nil {
				peerDone <- err
				return
			}
		}
	}()

	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil)
	session, err := connectWithin(ctx, client, &recordingTransport{Transport: clientTransport})
	require.Error(t, err)
	assert.Nil(t, session)
	assert.Contains(t, strings.ToLower(err.Error()), "protocol")

	select {
	case readErr := <-peerDone:
		require.Error(t, readErr)
		assert.NotErrorIs(t, readErr, context.DeadlineExceeded, "the client closed the connection")
	case <-ctx.Done():
		t.Fatal("the connection was left open after the failed handshake")
	}
}

// TestSession_CallToolTimeoutCoversBlockedWrite verifies the request timeout also bounds
// writing the request: a server that stops reading its input cannot block CallTool, Ping or
// Stop past the timeout.
func TestSession_CallToolTimeoutCoversBlockedWrite(t *testing.T) {
	t.Parallel()

	clientTransport, peer := newRawPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Complete the handshake, then stop reading.
	go func() { _ = completeHandshake(ctx, peer) }()
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil)
	transport := &recordingTransport{Transport: clientTransport}
	cs, err := connectWithin(ctx, client, transport)
	require.NoError(t, err)

	session := NewSession(&ParsedConfig{Name: "stalled", Timeout: 300 * time.Millisecond})
	session.session = cs
	session.conn = transport.connection()
	session.status = StatusRunning

	started := time.Now()
	_, err = session.CallTool(context.Background(), "anything", map[string]any{"payload": "x"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorIs(t, err, errUtils.ErrMCPToolResultUnknown, "the server can still read the request")
	assert.Less(t, time.Since(started), 5*time.Second, "the blocked write must not outlast the timeout")

	// The model is told that the outcome is unknown, not that the call failed.
	canceled, cancelCall := context.WithCancel(context.Background())
	cancelCall()
	tool := &BridgedTool{serverName: "stalled", mcpTool: &mcpsdk.Tool{Name: "anything"}, session: session}
	result, err := tool.Execute(canceled, nil)
	require.NoError(t, err)
	assert.False(t, result.Success)
	require.ErrorIs(t, result.Error, errUtils.ErrMCPToolResultUnknown)
	require.ErrorIs(t, result.Error, context.Canceled)
	assert.Contains(t, result.Output, "outcome is unknown")
	assert.NotContains(t, result.Output, "failed")

	require.ErrorIs(t, session.Ping(context.Background()), context.DeadlineExceeded)

	// Stop is not blocked by the stuck requests: it closes the connection, which ends them.
	stopped := make(chan struct{})
	go func() {
		_ = session.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop waited on the stuck request")
	}
	assert.Equal(t, StatusStopped, session.Status())
}

// TestRunWithin_ReturnsResultBeforeDeadline verifies a request that finishes in time returns
// its own result and error.
func TestRunWithin_ReturnsResultBeforeDeadline(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	value, err := runWithin(ctx, func() (string, error) { return "done", nil })
	require.NoError(t, err)
	assert.Equal(t, "done", value)

	_, err = runWithin(ctx, func() (string, error) { return "", assert.AnError })
	assert.ErrorIs(t, err, assert.AnError)
}

// blockingConn is a connection whose Close never returns, standing in for an HTTP connection
// whose DELETE request hangs.
type blockingConn struct{ mcpsdk.Connection }

func (blockingConn) Close() error { select {} }

// TestCloseSession_GivesUpWhenCloseHangs verifies Stop is bounded even when neither the
// graceful close nor closing the connection finishes: it reports ErrMCPServerStopTimeout.
func TestCloseSession_GivesUpWhenCloseHangs(t *testing.T) {
	t.Parallel()

	clientTransport, peer := newRawPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { _ = completeHandshake(ctx, peer) }()
	signaling := newSignalingTransport(clientTransport)
	transport := &recordingTransport{Transport: signaling}
	cs, err := connectWithin(ctx, mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil), transport)
	require.NoError(t, err)
	t.Cleanup(transport.closeConnection)

	// A request stuck writing keeps the graceful close waiting.
	go func() { _, _ = cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "anything"}) }()
	select {
	case <-signaling.started:
	case <-ctx.Done():
		t.Fatal("the tool call never started")
	}

	started := time.Now()
	err = closeSession(cs, blockingConn{}, 100*time.Millisecond)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStopTimeout)
	assert.Less(t, time.Since(started), 5*time.Second)
}

// TestSession_StartBoundsCredentialResolution verifies the server's timeout also limits the
// start options that resolve credentials, even one that ignores its context.
func TestSession_StartBoundsCredentialResolution(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	blockingOpt := func(_ context.Context, _ *ParsedConfig, env []string) ([]string, error) {
		<-release // Ignores the context, as a blocking identity step would.
		return env, nil
	}

	session := NewSession(&ParsedConfig{Name: "slow-auth", Command: "unused", Timeout: 200 * time.Millisecond})
	started := time.Now()
	err := session.Start(context.Background(), blockingOpt)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStartFailed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 5*time.Second)
	assert.Equal(t, StatusError, session.Status())
}

// TestStdioTransport_KillsServerThatIgnoresStdinEOF verifies closing a stdio connection stops a
// server that ignores stdin EOF and SIGTERM within Stop's budget. With the SDK's default
// terminate duration (5s per step) the server outlived Stop and, when Atmos exited right after,
// kept running.
func TestStdioTransport_KillsServerThatIgnoresStdinEOF(t *testing.T) {
	t.Parallel()

	exe, err := os.Executable()
	require.NoError(t, err)
	session := NewSession(&ParsedConfig{Name: "stubborn", Command: exe})
	session.suppressStderr = true
	transport := session.buildTransport(context.Background(), append(os.Environ(), envRunStubbornServer+"=1"))

	conn, err := transport.Connect(context.Background())
	require.NoError(t, err)
	// Wait until the server ignores SIGTERM, so only the kill can stop it.
	readCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ready, err := conn.Read(readCtx)
	require.NoError(t, err)
	notification, ok := ready.(*jsonrpc.Request)
	require.True(t, ok)
	require.Equal(t, "ready", notification.Method)

	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = conn.Close()
	}()
	select {
	case <-closed:
	case <-time.After(stopGrace):
		t.Fatal("the stdio server outlived Stop's budget")
	}
}

// closeSignalTransport closes closed when the connection it opened is closed, so a test can
// tell that a failed start released the server.
type closeSignalTransport struct {
	mcpsdk.Transport
	closed chan struct{}
	once   sync.Once
}

func newCloseSignalTransport(inner mcpsdk.Transport) *closeSignalTransport {
	return &closeSignalTransport{Transport: inner, closed: make(chan struct{})}
}

func (t *closeSignalTransport) Connect(ctx context.Context) (mcpsdk.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &closeSignalConn{Connection: conn, transport: t}, nil
}

type closeSignalConn struct {
	mcpsdk.Connection
	transport *closeSignalTransport
}

func (c *closeSignalConn) Close() error {
	c.transport.once.Do(func() { close(c.transport.closed) })
	return c.Connection.Close()
}

// requireClosed fails the test when the connection is not closed in time.
func requireClosed(t *testing.T, transport *closeSignalTransport) {
	t.Helper()
	select {
	case <-transport.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection to the stuck server was left open")
	}
}

// TestConnectWithin_StuckHandshakeClosesConnection verifies a handshake stuck writing to a
// server that stopped reading returns at the deadline and closes the connection. The write
// does not honor the deadline, so without the close a stdio child would keep running.
func TestConnectWithin_StuckHandshakeClosesConnection(t *testing.T) {
	t.Parallel()

	clientTransport, _ := newRawPeer(t) // The peer never reads: the initialize write blocks.
	signal := newCloseSignalTransport(clientTransport)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil)
	started := time.Now()
	session, err := connectWithin(ctx, client, &recordingTransport{Transport: signal})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Nil(t, session)
	assert.Less(t, time.Since(started), 5*time.Second)
	requireClosed(t, signal)
}

// TestSession_StartBoundsStuckToolListing verifies a tool listing stuck writing to a server that
// completed the handshake and then stopped reading fails the start at the deadline, closes the
// connection, and leaves Stop free to run: Start holds the session lock while it lists tools.
func TestSession_StartBoundsStuckToolListing(t *testing.T) {
	t.Parallel()

	clientTransport, peer := newRawPeer(t)
	peerCtx, cancelPeer := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelPeer()
	go func() { _ = completeHandshake(peerCtx, peer) }()
	signal := newCloseSignalTransport(clientTransport)

	session := NewSession(&ParsedConfig{Name: "stuck-list"})
	session.client = mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	started := time.Now()
	err := session.handshakeAndListTools(ctx, &recordingTransport{Transport: signal})
	require.ErrorIs(t, err, errUtils.ErrMCPServerToolListFailed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 5*time.Second, "the stuck write must not outlast the deadline")
	assert.Equal(t, StatusError, session.Status())
	requireClosed(t, signal)
	require.NoError(t, session.Stop())
}

// recordingRoundTripper records each request it receives and answers it at once.
type recordingRoundTripper struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (r *recordingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, req)
	r.mu.Unlock()
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

// TestHeaderRoundTripper_BoundsOnlyTheClosingDelete verifies the HTTP client adds the configured
// headers to every request and puts a deadline only on the DELETE request that closes the
// session, so the long-lived event stream and ordinary requests are never cut.
func TestHeaderRoundTripper_BoundsOnlyTheClosingDelete(t *testing.T) {
	t.Parallel()

	base := &recordingRoundTripper{}
	client := &http.Client{Transport: headerRoundTripper{headers: map[string]string{"X-Team": "platform"}, base: base}}
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		req, err := http.NewRequestWithContext(context.Background(), method, "http://mcp.invalid/mcp", nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	require.Len(t, base.requests, 3)
	for _, req := range base.requests {
		assert.Equal(t, "platform", req.Header.Get("X-Team"), req.Method)
		_, hasDeadline := req.Context().Deadline()
		assert.Equal(t, req.Method == http.MethodDelete, hasDeadline, "only DELETE is bounded, got %s", req.Method)
	}
}

// TestHTTPClient_DeleteToUnresponsiveServerReturns verifies the DELETE that closes an HTTP
// session returns when the server never answers, also for a server without headers, which
// previously used the SDK's default client with no bound at all.
func TestHTTPClient_DeleteToUnresponsiveServerReturns(t *testing.T) {
	t.Parallel()

	server := newHangingHTTPServer(t)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, server.URL, nil)
	require.NoError(t, err)

	started := time.Now()
	resp, err := httpClientWithHeaders(nil).Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), closeRequestTimeout+3*time.Second)
}

// TestSession_StdioServerOutlivesStartContext verifies a stdio server keeps running after the
// context passed to Start is canceled: callers start servers under a short-lived context and
// call their tools later.
func TestSession_StdioServerOutlivesStartContext(t *testing.T) {
	t.Parallel()

	session := NewSession(stdioTestServerConfig(t, 10*time.Second))
	startCtx, cancel := context.WithCancel(context.Background())
	require.NoError(t, session.Start(startCtx))
	t.Cleanup(func() { _ = session.Stop() })
	cancel()

	// Give a killed process time to exit before checking.
	time.Sleep(200 * time.Millisecond)
	result, err := session.CallTool(context.Background(), testToolEcho, map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, "ok", ExtractTextContent(result))
	require.NoError(t, session.Ping(context.Background()))
}

// TestSession_StartHonorsTimeout verifies the per-server timeout limits the start handshake.
func TestSession_StartHonorsTimeout(t *testing.T) {
	t.Parallel()

	server := newHangingHTTPServer(t)
	session := NewSession(&ParsedConfig{Name: "hang", Type: "http", URL: server.URL, Timeout: 300 * time.Millisecond})

	started := time.Now()
	err := session.Start(context.Background())
	elapsed := time.Since(started)

	require.Error(t, err)
	assert.Less(t, elapsed, 10*time.Second, "start must give up after the configured timeout")
	assert.Equal(t, StatusError, session.Status())
}

// TestSession_ToolListingHonorsTimeout verifies the per-server timeout also limits listing the
// server's tools after the handshake.
func TestSession_ToolListingHonorsTimeout(t *testing.T) {
	t.Parallel()

	server := newHangingListHTTPServer(t)
	session := NewSession(&ParsedConfig{Name: "hang-list", Type: "http", URL: server.URL, Timeout: 500 * time.Millisecond})

	started := time.Now()
	err := session.Start(context.Background())
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrMCPServerToolListFailed)
	assert.Less(t, time.Since(started), 10*time.Second)
	assert.Equal(t, StatusError, session.Status())
}

// TestSession_CallToolHonorsTimeout verifies the per-server timeout limits each tool call.
func TestSession_CallToolHonorsTimeout(t *testing.T) {
	t.Parallel()

	server := newTestHTTPServer(t)
	session := NewSession(&ParsedConfig{Name: "slow", Type: "http", URL: server.URL, Timeout: 500 * time.Millisecond})
	require.NoError(t, session.Start(context.Background()))
	t.Cleanup(func() { _ = session.Stop() })

	started := time.Now()
	_, err := session.CallTool(context.Background(), testToolBlock, map[string]any{})
	elapsed := time.Since(started)

	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, elapsed, 10*time.Second)

	// A fast tool on the same session still works: the timeout applies per request.
	result, err := session.CallTool(context.Background(), testToolEcho, map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, "ok", ExtractTextContent(result))
}

// TestSession_CallerDeadlineStillApplies verifies a shorter caller deadline is kept: the
// per-server timeout never extends it.
func TestSession_CallerDeadlineStillApplies(t *testing.T) {
	t.Parallel()

	server := newTestHTTPServer(t)
	session := NewSession(&ParsedConfig{Name: "slow", Type: "http", URL: server.URL, Timeout: time.Minute})
	require.NoError(t, session.Start(context.Background()))
	t.Cleanup(func() { _ = session.Stop() })

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := session.CallTool(ctx, testToolBlock, map[string]any{})
	require.Error(t, err)
	assert.Less(t, time.Since(started), 10*time.Second)
}

func TestSession_RequestTimeout(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 2*time.Second, NewSession(&ParsedConfig{Timeout: 2 * time.Second}).requestTimeout())
	assert.Equal(t, defaultTimeout, NewSession(&ParsedConfig{}).requestTimeout(), "unset timeout falls back to the default")
}

// TestRegisterMCPTools_StdioToolsWorkAfterRegistration verifies tools of a stdio server can be
// called after RegisterMCPTools returns, which is when `atmos ai` commands use them.
func TestRegisterMCPTools_StdioToolsWorkAfterRegistration(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)

	registry := tools.NewRegistry()
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.MCP.Servers = map[string]schema.MCPServerConfig{
		"local": {Command: exe, Env: map[string]string{envRunStdioServer: "1"}, Timeout: "10s"},
	}

	mgr, err := RegisterMCPTools(registry, atmosConfig, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, mgr)
	t.Cleanup(func() { _ = mgr.StopAll() })

	time.Sleep(200 * time.Millisecond)
	var echo tools.Tool
	for _, tool := range registry.List() {
		if strings.HasSuffix(tool.Name(), testToolEcho) {
			echo = tool
		}
	}
	require.NotNil(t, echo, "the echo tool is registered")

	result, err := echo.Execute(context.Background(), map[string]interface{}{})
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.Success)
	assert.Contains(t, result.Output, "ok")
}

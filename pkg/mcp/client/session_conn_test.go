package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	log "github.com/cloudposse/atmos/pkg/logger"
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
// graceful close nor closing the connection finishes: it reports ErrMCPServerStopUnconfirmed.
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
	err = closeSession(ctx, cs, blockingConn{}, 100*time.Millisecond)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStopUnconfirmed)
	assert.Less(t, time.Since(started), 5*time.Second)
}

// TestSession_StopTimeoutKeepsSession verifies a stop that was not confirmed does not report the
// server as stopped, and that a later Stop confirms it once the close finishes.
func TestSession_StopTimeoutKeepsSession(t *testing.T) {
	t.Parallel()

	clientTransport, peer := newRawPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() { _ = completeHandshake(ctx, peer) }()
	signaling := newSignalingTransport(clientTransport)
	transport := &recordingTransport{Transport: signaling}
	cs, err := connectWithin(ctx, mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil), transport)
	require.NoError(t, err)
	t.Cleanup(transport.closeConnection)

	// A request stuck writing keeps the close waiting, and closing the connection hangs too.
	go func() { _, _ = cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "anything"}) }()
	select {
	case <-signaling.started:
	case <-ctx.Done():
		t.Fatal("the tool call never started")
	}
	session := NewSession(&ParsedConfig{Name: "stuck"})
	session.session, session.conn, session.status = cs, blockingConn{}, StatusRunning

	require.ErrorIs(t, session.Stop(), errUtils.ErrMCPServerStopUnconfirmed)
	assert.Equal(t, StatusError, session.Status())
	require.ErrorIs(t, session.LastError(), errUtils.ErrMCPServerStopUnconfirmed)
	require.ErrorIs(t, session.Ping(ctx), errUtils.ErrMCPServerNotRunning, "a session that is being stopped takes no requests")

	require.ErrorIs(t, session.Stop(), errUtils.ErrMCPServerStopUnconfirmed, "the close is still not confirmed")

	transport.closeConnection()
	assert.NotErrorIs(t, session.Stop(), errUtils.ErrMCPServerStopUnconfirmed)
	assert.Equal(t, StatusStopped, session.Status())
}

// newDeleteTestServer serves newTestMCPServer over HTTP. The function onDelete answers the requests
// that close a session, or returns false to let the MCP server do it.
func newDeleteTestServer(t *testing.T, onDelete func(http.ResponseWriter, *http.Request) bool) *httptest.Server {
	t.Helper()
	mcpServer := newTestHTTPServer(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && onDelete(w, r) {
			return
		}
		mcpServer.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestSession_StopRetriesHTTPClose verifies a server that did not answer the request that closes the
// session is not reported as stopped, that nothing replaces the session meanwhile, and that the request
// is sent again: by Stop, by StopAll and before a new start.
func TestSession_StopRetriesHTTPClose(t *testing.T) {
	t.Parallel()

	for name, retry := range map[string]func(*Manager, *Session) error{
		"stop":     func(_ *Manager, s *Session) error { return s.Stop() },
		"stop all": func(m *Manager, _ *Session) error { return m.StopAll() },
		"start":    func(_ *Manager, s *Session) error { return s.Start(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var hang atomic.Bool
			hang.Store(true)
			var mu sync.Mutex
			var deleted []string // The sessions whose deletion reached the server, in order.
			server := newDeleteTestServer(t, func(_ http.ResponseWriter, r *http.Request) bool {
				mu.Lock()
				deleted = append(deleted, r.Header.Get(mcpSessionIDHeader))
				mu.Unlock()
				if hang.Load() {
					<-r.Context().Done()
					return true
				}
				return false
			})
			session := NewSession(&ParsedConfig{Name: "demo", Type: "http", URL: server.URL, Timeout: 10 * time.Second})
			manager := &Manager{sessions: map[string]*Session{"demo": session}}
			// The test server closes only after the session's event stream ended.
			t.Cleanup(func() { _ = session.Stop() })
			require.NoError(t, session.Start(context.Background()))

			err := session.Stop()
			require.ErrorIs(t, err, errUtils.ErrMCPServerStopUnconfirmed)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Equal(t, StatusError, session.Status())
			require.ErrorIs(t, retry(manager, session), errUtils.ErrMCPServerStopUnconfirmed, "the server still does not answer")
			assert.Equal(t, StatusError, session.Status())

			hang.Store(false)
			require.NoError(t, retry(manager, session))
			wantStatus := StatusStopped
			if name == "start" {
				wantStatus = StatusRunning
			}
			assert.Equal(t, wantStatus, session.Status())

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, deleted, 3)
			assert.NotEmpty(t, deleted[0])
			assert.Equal(t, []string{deleted[0], deleted[0], deleted[0]}, deleted, "every request closes the same session")
		})
	}
}

// TestSession_StopChecksDeleteStatus verifies which answers to the request that closes an HTTP session
// confirm the stop. The SDK ignores the status.
func TestSession_StopChecksDeleteStatus(t *testing.T) {
	t.Parallel()

	for status, confirmed := range map[int]bool{
		http.StatusOK:                  true,
		http.StatusNoContent:           true,
		http.StatusNotFound:            true,
		http.StatusMethodNotAllowed:    true,
		http.StatusFound:               false,
		http.StatusTemporaryRedirect:   false, // Without a location there is nothing to follow.
		http.StatusUnauthorized:        false,
		http.StatusInternalServerError: false,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			server := newDeleteTestServer(t, func(w http.ResponseWriter, _ *http.Request) bool {
				w.WriteHeader(status)
				return true
			})
			session := NewSession(&ParsedConfig{Name: "demo", Type: "http", URL: server.URL, Timeout: 10 * time.Second})
			require.NoError(t, session.Start(context.Background()))

			err := session.Stop()
			if confirmed {
				require.NoError(t, err)
				assert.Equal(t, StatusStopped, session.Status())
				return
			}
			require.ErrorIs(t, err, errUtils.ErrMCPServerStopUnconfirmed)
			assert.ErrorContains(t, err, fmt.Sprintf("HTTP status %d", status))
			assert.Equal(t, StatusError, session.Status())
		})
	}
}

// TestSession_StopFollowsRedirectedDelete verifies a redirected closing request confirms the stop only
// when the HTTP client sends a DELETE request to the new location and the server there confirms it.
func TestSession_StopFollowsRedirectedDelete(t *testing.T) {
	t.Parallel()

	for name, tt := range map[string]struct {
		redirect  int
		location  string
		status    int // Answer of the new location.
		confirmed bool
	}{
		"permanent redirect, deleted":  {redirect: http.StatusPermanentRedirect, location: "/moved", status: http.StatusNoContent, confirmed: true},
		"temporary redirect, rejected": {redirect: http.StatusTemporaryRedirect, location: "/moved", status: http.StatusInternalServerError},
		"endless redirect":             {redirect: http.StatusTemporaryRedirect, location: "/moved", status: http.StatusTemporaryRedirect},
		"redirect to a GET request":    {redirect: http.StatusFound, location: "/moved", status: http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var moved atomic.Int32
			mcpServer := newTestHTTPServer(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/moved":
					if r.Method == http.MethodDelete {
						moved.Add(1)
					}
					w.Header().Set("Location", tt.location)
					w.WriteHeader(tt.status)
				case r.Method == http.MethodDelete:
					w.Header().Set("Location", tt.location)
					w.WriteHeader(tt.redirect)
				default:
					mcpServer.Config.Handler.ServeHTTP(w, r)
				}
			}))
			t.Cleanup(server.Close)
			session := NewSession(&ParsedConfig{Name: "demo", Type: "http", URL: server.URL, Timeout: 10 * time.Second})
			require.NoError(t, session.Start(context.Background()))

			err := session.Stop()
			if tt.confirmed {
				require.NoError(t, err)
				assert.Equal(t, StatusStopped, session.Status())
				assert.EqualValues(t, 1, moved.Load())
				return
			}
			require.ErrorIs(t, err, errUtils.ErrMCPServerStopUnconfirmed)
			assert.Equal(t, StatusError, session.Status())
			require.ErrorIs(t, session.Stop(), errUtils.ErrMCPServerStopUnconfirmed, "the request is sent again")
		})
	}
}

// TestSession_StartHonorsDeadlineWhileClosing verifies a start that first closes an earlier session
// returns at the caller's deadline, keeps the earlier session, and uses the time that is left when the
// close is confirmed.
func TestSession_StartHonorsDeadlineWhileClosing(t *testing.T) {
	t.Parallel()

	var reject, hang atomic.Bool
	reject.Store(true)
	server := newDeleteTestServer(t, func(w http.ResponseWriter, r *http.Request) bool {
		if hang.Load() {
			<-r.Context().Done()
			return true
		}
		if reject.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}
		return false
	})
	session := NewSession(&ParsedConfig{Name: "demo", Type: "http", URL: server.URL, Timeout: 10 * time.Second})
	t.Cleanup(func() { _ = session.Stop() })
	require.NoError(t, session.Start(context.Background()))
	require.ErrorIs(t, session.Stop(), errUtils.ErrMCPServerStopUnconfirmed)
	earlier := session.session

	hang.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := session.Start(ctx)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStartFailed)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStopUnconfirmed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), closeRequestTimeout, "the deadline of the caller is earlier than the close timeout")
	assert.Same(t, earlier, session.session)

	hang.Store(false)
	reject.Store(false)
	require.NoError(t, session.Start(context.Background()))
	assert.Equal(t, StatusRunning, session.Status())
	assert.NotSame(t, earlier, session.session)
}

// TestSession_FailedListingKeepsSession verifies a server whose tool listing fails is not forgotten when it
// does not confirm the close: Stop, StopAll and the next Start send the closing request again.
func TestSession_FailedListingKeepsSession(t *testing.T) {
	t.Parallel()

	for name, retry := range map[string]func(*Manager, *Session) error{
		"stop":     func(_ *Manager, s *Session) error { return s.Stop() },
		"stop all": func(m *Manager, _ *Session) error { return m.StopAll() },
		"start":    func(_ *Manager, s *Session) error { return s.Start(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var broken atomic.Bool
			broken.Store(true)
			deleted := make(chan string, 10) // The sessions whose deletion reached the server.
			mcpServer := newTestHTTPServer(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if r.Method == http.MethodDelete {
					deleted <- r.Header.Get(mcpSessionIDHeader)
				}
				if broken.Load() && (r.Method == http.MethodDelete || bytes.Contains(body, []byte(`"tools/list"`))) {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				mcpServer.Config.Handler.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)
			session := NewSession(&ParsedConfig{Name: "demo", Type: "http", URL: server.URL, Timeout: 10 * time.Second})
			manager := &Manager{sessions: map[string]*Session{"demo": session}}
			t.Cleanup(func() { _ = session.Stop() })

			require.ErrorIs(t, session.Start(context.Background()), errUtils.ErrMCPServerToolListFailed)
			assert.Equal(t, StatusError, session.Status())
			first := <-deleted
			assert.NotEmpty(t, first)
			require.ErrorIs(t, retry(manager, session), errUtils.ErrMCPServerStopUnconfirmed)

			broken.Store(false)
			require.NoError(t, retry(manager, session))
			assert.Equal(t, name == "start", session.isOpen())
			require.NotEmpty(t, deleted)
			for range len(deleted) {
				assert.Equal(t, first, <-deleted, "every request closes the first session")
			}
		})
	}
}

// TestCloseSession_HonorsContext verifies closing a stuck session returns when the context ends, before
// the grace periods do.
func TestCloseSession_HonorsContext(t *testing.T) {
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
	go func() { _, _ = cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "anything"}) }()
	select {
	case <-signaling.started:
	case <-ctx.Done():
		t.Fatal("the tool call never started")
	}

	closeCtx, cancelClose := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancelClose()
	started := time.Now()
	err = closeSession(closeCtx, cs, blockingConn{}, time.Minute)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStopUnconfirmed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(started), 5*time.Second)
}

// TestManager_StopAllWarnsAboutUnconfirmedStop verifies the user learns that a server did not confirm
// the stop: the commands that call StopAll exit and ignore its error.
func TestManager_StopAllWarnsAboutUnconfirmedStop(t *testing.T) {
	for status, wantWarning := range map[int]bool{http.StatusNoContent: false, http.StatusInternalServerError: true} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := newDeleteTestServer(t, func(w http.ResponseWriter, _ *http.Request) bool {
				w.WriteHeader(status)
				return true
			})
			session := NewSession(&ParsedConfig{Name: "demo", Type: "http", URL: server.URL, Timeout: 10 * time.Second})
			manager := &Manager{sessions: map[string]*Session{"demo": session}}
			require.NoError(t, session.Start(context.Background()))

			var logs bytes.Buffer
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			err := manager.StopAll()
			assert.Equal(t, wantWarning, err != nil)
			assert.Equal(t, wantWarning, strings.Contains(logs.String(), "keep its session open"), logs.String())
			assert.Equal(t, wantWarning, strings.Contains(logs.String(), "demo"), logs.String())
		})
	}
}

// TestHeaderRoundTripper_NoSessionToDelete verifies no DELETE request is sent to a server that did not
// create a session, so a stateless server that rejects DELETE requests counts as stopped.
func TestHeaderRoundTripper_NoSessionToDelete(t *testing.T) {
	t.Parallel()

	base := &recordingRoundTripper{}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, "http://mcp.invalid/mcp", nil)
	require.NoError(t, err)
	resp, err := (&http.Client{Transport: &headerRoundTripper{base: base}}).Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Empty(t, base.requests)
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
	client := &http.Client{Transport: &headerRoundTripper{headers: map[string]string{"X-Team": "platform"}, base: base}}
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		req, err := http.NewRequestWithContext(context.Background(), method, "http://mcp.invalid/mcp", nil)
		require.NoError(t, err)
		req.Header.Set(mcpSessionIDHeader, "demo")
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

	req.Header.Set(mcpSessionIDHeader, "demo")

	started := time.Now()
	resp, err := (&http.Client{Transport: newHeaderRoundTripper(nil)}).Do(req)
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

// envRunStdioServer makes the test binary act as a stdio MCP server, so tests can launch a
// real server subprocess on every platform (via os.Executable) without external binaries.
const envRunStdioServer = "_ATMOS_TEST_MCP_STDIO_SERVER"

// envRunStubbornServer makes the test binary act as a stdio server that ignores both stdin EOF
// and SIGTERM, so only a kill stops it. It announces with readyNotification that it ignores
// SIGTERM.
const envRunStubbornServer = "_ATMOS_TEST_MCP_STUBBORN_SERVER"

// readyNotification is the JSON-RPC notification the stubborn server writes once it is ready.
const readyNotification = `{"jsonrpc":"2.0","method":"ready"}`

// Test tool names served by newTestMCPServer.
const (
	testToolEcho  = "echo"
	testToolBlock = "block"
)

func TestMain(m *testing.M) {
	if os.Getenv(envRunStdioServer) == "1" {
		_ = newTestMCPServer().Run(context.Background(), &mcpsdk.StdioTransport{})
		os.Exit(0)
	}
	if os.Getenv(envRunStubbornServer) == "1" {
		runStubbornServer()
	}
	os.Exit(m.Run())
}

// runStubbornServer ignores SIGTERM, reports that it is ready, reads stdin to EOF and keeps
// running after it.
func runStubbornServer() {
	signal.Ignore(syscall.SIGTERM)
	_, _ = os.Stdout.WriteString(readyNotification + "\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
	time.Sleep(time.Minute)
	os.Exit(0)
}

// newTestMCPServer returns an MCP server with an `echo` tool that answers at once and a
// `block` tool that only returns when its request is canceled.
func newTestMCPServer() *mcpsdk.Server {
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "test-server", Version: "1.0.0"}, nil)
	server.AddTool(&mcpsdk.Tool{Name: testToolEcho, InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "ok"}}}, nil
		})
	server.AddTool(&mcpsdk.Tool{Name: testToolBlock, InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
	return server
}

// newTestHTTPServer serves newTestMCPServer over the Streamable HTTP transport on a local
// test listener.
func newTestHTTPServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := newTestMCPServer()
	httpServer := httptest.NewServer(mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server {
		return server
	}, nil))
	t.Cleanup(httpServer.Close)
	return httpServer
}

// newHangingHTTPServer accepts connections but never answers, to exercise timeouts.
func newHangingHTTPServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(time.Minute):
		}
	}))
	t.Cleanup(func() {
		close(release)
		httpServer.Close()
	})
	return httpServer
}

// newHangingListHTTPServer completes the MCP handshake but never answers tools/list.
func newHangingListHTTPServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	mcpHandler := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server {
		return newTestMCPServer()
	}, nil)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"tools/list"`)) {
			select {
			case <-release:
			case <-r.Context().Done():
			case <-time.After(time.Minute):
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		mcpHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		close(release)
		httpServer.Close()
	})
	return httpServer
}

// stdioTestServerConfig returns a parsed config that launches the test binary as a stdio
// MCP server.
func stdioTestServerConfig(t *testing.T, timeout time.Duration) *ParsedConfig {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return &ParsedConfig{
		Name:    "stdio-test",
		Command: exe,
		Env:     map[string]string{envRunStdioServer: "1"},
		Type:    "stdio",
		Timeout: timeout,
	}
}

// Verify BridgedTool sets its own executor timeout.
var _ tools.TimeoutProvider = (*BridgedTool)(nil)

func TestBridgedTool_TimeoutFollowsServerConfig(t *testing.T) {
	t.Parallel()

	configured := BridgeTools(withTools(NewSession(&ParsedConfig{Name: "slow", Command: "echo", Timeout: 2 * time.Minute})))
	require.Len(t, configured, 1)
	assert.Equal(t, 2*time.Minute, configured[0].Timeout())

	unset := BridgeTools(withTools(NewSession(&ParsedConfig{Name: "default", Command: "echo"})))
	require.Len(t, unset, 1)
	assert.Equal(t, defaultTimeout, unset[0].Timeout())

	assert.Zero(t, (&BridgedTool{}).Timeout(), "a tool without a session sets no limit of its own")
}

// withTools gives a session one tool, as if the server had listed it.
func withTools(session *Session) *Session {
	session.tools = []*mcpsdk.Tool{{Name: "tool_a", Description: "Tool A"}}
	return session
}

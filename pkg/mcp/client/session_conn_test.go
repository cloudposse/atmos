package client

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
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
	go func() { _ = answerRequest(ctx, peer, "initialize", rawPeerInit) }()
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
	assert.Less(t, time.Since(started), 5*time.Second, "the blocked write must not outlast the timeout")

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
	go func() { _ = answerRequest(ctx, peer, "initialize", rawPeerInit) }()
	transport := &recordingTransport{Transport: clientTransport}
	cs, err := connectWithin(ctx, mcpsdk.NewClient(&mcpsdk.Implementation{Name: "atmos-test", Version: "1"}, nil), transport)
	require.NoError(t, err)
	t.Cleanup(transport.closeConnection)

	// A request stuck writing keeps the graceful close waiting.
	go func() { _, _ = cs.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "anything"}) }()
	time.Sleep(50 * time.Millisecond)

	started := time.Now()
	err = closeSession(cs, blockingConn{}, 100*time.Millisecond)
	require.ErrorIs(t, err, errUtils.ErrMCPServerStopTimeout)
	assert.Less(t, time.Since(started), 5*time.Second)
}

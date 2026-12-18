package client

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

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

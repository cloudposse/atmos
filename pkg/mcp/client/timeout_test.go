package client

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/schema"
)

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

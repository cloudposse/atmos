package auth

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/plugin/credential"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/testkit/fakeplugin"
	"github.com/cloudposse/atmos/pkg/schema"
)

const browserCallTimeout = 750 * time.Millisecond

type browserWaitFixture struct {
	wait        time.Duration
	interactive bool
	fields      map[string]string
}

var browserWaitFixtures = map[string]browserWaitFixture{
	"browser-wait":           {wait: 3 * browserCallTimeout, interactive: true},
	"browser-wait-stalled":   {wait: 30 * time.Second, interactive: true},
	"browser-wait-quiet":     {},
	"browser-wait-malformed": {interactive: true, fields: map[string]string{"url": "synthetic-private-browser-url"}},
}

// sendBrowserWait simulates a helper that owns the callback after the browser was opened.
func sendBrowserWait(stream grpc.ServerStreamingServer[pluginv1.AuthenticateEvent], invocation *pluginv1.Invocation, fixture browserWaitFixture) error {
	if invocation.GetInteractive() != fixture.interactive {
		return status.Error(codes.InvalidArgument, "interactive policy was not forwarded")
	}
	deadline, _ := stream.Context().Deadline()
	record, err := json.Marshal(deviceWaitObservation{PID: os.Getpid(), RPCDeadline: deadline})
	if err != nil {
		return err
	}
	if err := os.WriteFile("browser-wait.json", record, 0o600); err != nil {
		return err
	}
	if err := stream.Send(&pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Interaction{Interaction: &pluginv1.Interaction{
		Kind: browserWaitInteractionKind, Title: "synthetic-private-browser-title", Fields: fixture.fields,
	}}}); err != nil {
		return err
	}
	select {
	case <-stream.Context().Done():
		return stream.Context().Err()
	case <-time.After(fixture.wait):
	}
	return sendDeviceCredentials(stream)
}

func browserAuthentication(t *testing.T, name string, asIdentity bool) (*Definition, string, func(context.Context) (types.ICredentials, error)) {
	t.Helper()
	definition, directory := fakeDefinition(t, fakeplugin.ModeEcho)
	definition.Outputs = []string{"oidc/v1"}
	definition.Credentials = credential.New()
	definition.Services.Interactive = func() bool { return browserWaitFixtures[name].interactive }
	definition.Timeout = browserCallTimeout
	if !asIdentity {
		p := &provider{name: name, realm: "fixture", definition: definition, config: providerConfig(nil)}
		return definition, directory, p.Authenticate
	}
	i := &identity{name: name, realm: "fixture", definition: definition, accepts: []string{"secret-values/v1"}, config: &schema.Identity{Kind: "plugin/browser"}}
	return definition, directory, func(ctx context.Context) (types.ICredentials, error) {
		return i.Authenticate(ctx, &types.PluginCredentials{Type: "secret-values/v1", ExpiresAt: time.Now().Add(time.Hour), Data: map[string]any{"session": "fixture"}})
	}
}

func readBrowserWait(t *testing.T, directory string) deviceWaitObservation {
	t.Helper()
	record, err := os.ReadFile(filepath.Join(directory, "browser-wait.json"))
	require.NoError(t, err, "the auth RPC must run before it ends")
	var observed deviceWaitObservation
	require.NoError(t, json.Unmarshal(record, &observed))
	require.Positive(t, observed.PID)
	return observed
}

func TestBrowserWaitThroughRealPluginTransport(t *testing.T) {
	for _, asIdentity := range []bool{false, true} {
		t.Run(map[bool]string{false: "provider", true: "identity"}[asIdentity], func(t *testing.T) {
			stdout, stderr := captureUIStreams(t)
			_, directory, authenticate := browserAuthentication(t, "browser-wait", asIdentity)
			started := time.Now()
			credentials, err := authenticate(t.Context())
			require.NoError(t, err)
			require.GreaterOrEqual(t, time.Since(started), 3*browserCallTimeout)
			require.IsType(t, &types.PluginCredentials{}, credentials)
			require.Equal(t, "device-access-token", credentials.(*types.PluginCredentials).Data["access_token"])
			require.Empty(t, stdout.String())
			require.Equal(t, "Complete sign-in in your browser.\n", stderr.String())
			require.False(t, readBrowserWait(t, directory).RPCDeadline.IsZero())
		})
	}
}

func TestBrowserWaitTransportRejectsQuietAndMalformedPrompts(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{name: "browser-wait-quiet", err: errUtils.ErrPluginInteractionRequired},
		{name: "browser-wait-malformed", err: errUtils.ErrPluginProtocol},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr := captureUIStreams(t)
			_, _, authenticate := browserAuthentication(t, tt.name, false)
			credentials, err := authenticate(t.Context())
			require.ErrorIs(t, err, tt.err)
			require.Nil(t, credentials)
			require.NotContains(t, err.Error(), "synthetic-private")
			require.Empty(t, stdout.String())
			require.Empty(t, stderr.String())
		})
	}
}

func TestBrowserWaitIsBoundedByInteractionLimit(t *testing.T) {
	captureUIStreams(t)
	definition, directory, authenticate := browserAuthentication(t, "browser-wait-stalled", false)
	definition.InteractionLimit = 3 * browserCallTimeout
	started := time.Now()
	credentials, err := authenticate(t.Context())
	require.Nil(t, credentials)
	require.ErrorIs(t, err, errUtils.ErrPluginTimeout)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.GreaterOrEqual(t, time.Since(started), definition.InteractionLimit)
	require.Less(t, time.Since(started), 20*time.Second)
	observed := readBrowserWait(t, directory)
	require.Eventually(t, func() bool { return !processAlive(observed.PID) }, 20*time.Second, 20*time.Millisecond)
}

func TestBrowserWaitCancellationKillsPlugin(t *testing.T) {
	captureUIStreams(t)
	_, directory, authenticate := browserAuthentication(t, "browser-wait-stalled", true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := authenticate(ctx); result <- err }()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(directory, "browser-wait.json"))
		return err == nil
	}, 20*time.Second, 20*time.Millisecond)
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(20 * time.Second):
		t.Fatal("canceled browser wait must return")
	}
	observed := readBrowserWait(t, directory)
	require.Eventually(t, func() bool { return !processAlive(observed.PID) }, 20*time.Second, 20*time.Millisecond)
}

package auth

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
)

func TestBrowserWaitInteractionPresentsOnlyFixedText(t *testing.T) {
	stdout, stderr := captureUIStreams(t)
	prompt := &pluginv1.Interaction{Kind: "browser_wait", Title: "synthetic-private-title"}
	err := interactionHandler(t.Context(), true, defaultInteractionPresenter())(prompt)
	require.NoError(t, err)
	require.Empty(t, stdout.String())
	require.Equal(t, "Complete sign-in in your browser.\n", stderr.String())
}

func TestBrowserWaitInteractionRejectsFieldsAndUnavailableInvocations(t *testing.T) {
	for _, tt := range []struct {
		name        string
		interactive bool
		fields      map[string]string
		canceled    bool
		wantErr     error
	}{
		{name: "noninteractive", wantErr: errUtils.ErrPluginInteractionRequired},
		{name: "authorization URL", interactive: true, fields: map[string]string{"url": "https://issuer.example/?token=synthetic-private"}, wantErr: errUtils.ErrPluginProtocol},
		{name: "even empty values", interactive: true, fields: map[string]string{"message": ""}, wantErr: errUtils.ErrPluginProtocol},
		{name: "canceled", interactive: true, canceled: true, wantErr: context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr := captureUIStreams(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.canceled {
				cancel()
			}
			prompt := &pluginv1.Interaction{Kind: "browser_wait", Title: "synthetic-private-title", Fields: tt.fields}
			err := interactionHandler(ctx, tt.interactive, defaultInteractionPresenter())(prompt)
			require.ErrorIs(t, err, tt.wantErr)
			require.NotContains(t, err.Error(), "synthetic-private")
			require.Empty(t, stdout.String())
			require.Empty(t, stderr.String())
		})
	}
}

func TestBrowserWaitRequiresItsPresenter(t *testing.T) {
	t.Parallel()
	prompt := &pluginv1.Interaction{Kind: browserWaitInteractionKind}
	err := interactionHandler(t.Context(), true, interactionPresenter{
		deviceCode: func(string, string) { t.Error("browser wait used the device presenter") },
	})(prompt)
	require.ErrorIs(t, err, errUtils.ErrPluginInteractionRequired)
}

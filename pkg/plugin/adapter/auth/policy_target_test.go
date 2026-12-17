package auth

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	errUtils "github.com/cloudposse/atmos/errors"
	coreauth "github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/credentials"
	authregistry "github.com/cloudposse/atmos/pkg/auth/registry"
	"github.com/cloudposse/atmos/pkg/auth/validation"
	"github.com/cloudposse/atmos/pkg/plugin/credential"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/testkit/fakeplugin"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	"github.com/cloudposse/atmos/pkg/schema"
)

const policyTargetProviderKind = "plugin/target-test"

func sendPolicyTargetFixture(request *pluginv1.ProviderRequest, stream grpc.ServerStreamingServer[pluginv1.AuthenticateEvent]) error {
	data, err := structpb.NewStruct(map[string]any{"FIXTURE_TOKEN": "synthetic-token"})
	if err != nil {
		return err
	}
	result := &pluginv1.Credentials{
		Type: "environment/v1", ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)), Data: data,
		SensitiveKeys: []string{"FIXTURE_TOKEN"},
	}
	switch request.Name {
	case "verified":
		result.VerifiedTarget = &pluginv1.VerifiedCredentialTarget{Kind: "workspace", Id: "test-tenant"}
	case "invalid":
		result.VerifiedTarget = &pluginv1.VerifiedCredentialTarget{Kind: "workspace", Id: "invalid identifier"}
	}
	return stream.Send(&pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Result{Result: result}})
}

func TestRemotePluginCredentialPolicyTarget(t *testing.T) {
	t.Setenv("ATMOS_KEYRING_TYPE", "memory")
	t.Setenv("ATMOS_AUTH_REALM", "target-test")
	definition, _ := fakeDefinition(t, fakeplugin.ModeEcho)
	definition.Outputs = []string{"environment/v1"}
	definition.Credentials = credential.New()
	definition.Schema = func(any) error { return nil }
	release, err := authregistry.RegisterBatch(authregistry.Registration{
		Providers: map[string]authregistry.ProviderConfigConstructor{
			policyTargetProviderKind: ProviderConstructor(definition),
		},
	})
	require.NoError(t, err)
	t.Cleanup(release)

	const requireTarget = "input.delivery == 'identity' && " +
		"(!has(input.target) || input.target.source != 'plugin/target-test' || " +
		"input.target.kind != 'workspace' || input.target.id != 'test-tenant' || has(input.aws))"
	for _, tc := range []struct {
		name, provider, rule string
		denied               bool
	}{
		{name: "verified target delivered", provider: "verified", rule: requireTarget},
		{name: "legacy target absent", provider: "legacy", rule: requireTarget, denied: true},
		{name: "invalid target absent", provider: "invalid", rule: requireTarget, denied: true},
		{
			name: "legacy rule still accepts identity delivery", provider: "legacy",
			rule: "input.delivery != 'identity' || has(input.target) || has(input.aws)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "credentials.yaml"), []byte(fmt.Sprintf(`apiVersion: atmos/v1
kind: Policy
metadata: {name: plugin-target}
spec:
  policies:
    check-target:
      on: credentials
      action: deny
      rule: %q
`, tc.rule)), 0o600))
			t.Setenv("ATMOS_POLICY_DIR", dir)
			restore, err := admission.BeginInvocation()
			require.NoError(t, err)
			t.Cleanup(restore)

			config := &schema.AuthConfig{Providers: map[string]schema.Provider{
				tc.provider: {Kind: policyTargetProviderKind},
			}}
			manager, err := coreauth.NewAuthManager(config, credentials.NewCredentialStoreWithConfig(config), validation.NewValidator(), nil, dir)
			require.NoError(t, err)
			who, err := manager.AuthenticateProvider(t.Context(), tc.provider)
			if tc.denied {
				require.ErrorIs(t, err, errUtils.ErrPolicyDenied)
				require.Nil(t, who)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.provider, who.Provider)
		})
	}
}

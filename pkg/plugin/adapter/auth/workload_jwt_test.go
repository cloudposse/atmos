package auth

import (
	"encoding/base64"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/plugin/credential"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/testkit/fakeplugin"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// workloadBrokerFixtureName is the identity the fixture plugin treats as a workload broker,
	// such as an OpenBao JWT-auth identity.
	workloadBrokerFixtureName = "workload-broker"
	workloadFixtureAudience   = "openbao"
	workloadFixtureSubject    = "repo:acme/infra:ref:refs/heads/main"
	// workloadFixtureExpiry is the token's exp claim: 2100-01-01T00:00:00Z.
	workloadFixtureExpiry = 4102444800
)

// workloadFixtureToken is a workload identity JWT both the test and the fixture plugin process know.
var workloadFixtureToken = "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(
	`{"iss":"https://token.actions.githubusercontent.com","sub":"`+workloadFixtureSubject+`","aud":"`+workloadFixtureAudience+`","exp":4102444800}`,
)) + ".c2lnbmF0dXJl"

// exchangeWorkloadToken is the fixture broker: it accepts only the expected workload-jwt/v1
// envelope, with the token marked sensitive and its real audience and lifetime.
func exchangeWorkloadToken(request *pluginv1.IdentityAuthenticateRequest, stream grpc.ServerStreamingServer[pluginv1.AuthenticateEvent]) error {
	upstream := request.GetUpstream()
	fields := upstream.GetData().GetFields()
	if upstream.GetType() != types.WorkloadJWTContract ||
		fields["token"].GetStringValue() != workloadFixtureToken ||
		fields["audience"].GetStringValue() != workloadFixtureAudience ||
		fields["subject"].GetStringValue() != workloadFixtureSubject ||
		upstream.GetExpiresAt().GetSeconds() != workloadFixtureExpiry ||
		!slices.Contains(upstream.GetSensitiveKeys(), "token") {
		return status.Error(codes.InvalidArgument, "the workload token was not forwarded as workload-jwt/v1")
	}
	expiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	data, err := structpb.NewStruct(map[string]any{"VAULT_TOKEN": "fixture-vault-token"})
	if err != nil {
		return err
	}
	return stream.Send(&pluginv1.AuthenticateEvent{Event: &pluginv1.AuthenticateEvent_Result{Result: &pluginv1.Credentials{
		Type: "environment/v1", Data: data, ExpiresAt: timestamppb.New(expiry),
	}}})
}

func workloadBroker(t *testing.T, accepts []string) types.Identity {
	t.Helper()
	definition, _ := fakeDefinition(t, fakeplugin.ModeEcho)
	definition.Outputs = []string{"environment/v1"}
	definition.Credentials = credential.New()
	definition.Services.Interactive = func() bool { return false }
	materializer := NewMockMaterializer(gomock.NewController(t))
	materializer.EXPECT().SetRealm("fixture").AnyTimes()
	identity, err := IdentityConstructor(definition, accepts, func(string, *schema.Identity) Materializer { return materializer })(workloadBrokerFixtureName, &schema.Identity{
		Kind: "plugin/broker", Via: &schema.IdentityVia{Provider: "github-oidc"},
	})
	require.NoError(t, err)
	identity.SetRealm("fixture")
	return identity
}

func TestNativeIdentityReceivesBuiltInWorkloadToken(t *testing.T) {
	// The built-in github/oidc provider returns OIDCCredentials; a native identity that accepts
	// workload-jwt/v1 receives the token through the real plugin transport.
	upstream := &types.OIDCCredentials{Token: workloadFixtureToken, Provider: "github", Audience: workloadFixtureAudience}
	result, err := workloadBroker(t, []string{types.WorkloadJWTContract}).Authenticate(t.Context(), upstream)
	require.NoError(t, err)
	require.IsType(t, &types.PluginCredentials{}, result)
	require.Equal(t, "fixture-vault-token", result.(*types.PluginCredentials).Data["VAULT_TOKEN"])
}

func TestNativeIdentityThatAcceptsOnlyOAuthSessionsNeverReceivesWorkloadToken(t *testing.T) {
	// An identity that accepts only oidc/v1 fails before its plugin is called.
	upstream := &types.OIDCCredentials{Token: workloadFixtureToken, Provider: "github", Audience: workloadFixtureAudience}
	_, err := workloadBroker(t, []string{"oidc/v1"}).Authenticate(t.Context(), upstream)
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
	require.NotContains(t, err.Error(), workloadFixtureToken)
}

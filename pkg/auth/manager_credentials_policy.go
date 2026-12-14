package auth

import (
	"context"

	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
)

// WithCredentialEnvironmentDefaults records lower-priority variables a launcher
// will reapply under the prepared environment. It affects policy evidence only.
func WithCredentialEnvironmentDefaults(ctx context.Context, defaults map[string]string) context.Context {
	defer perf.Track(nil, "auth.WithCredentialEnvironmentDefaults")()
	return context.WithValue(ctx, credentialEnvironmentDefaultsKey{}, defaults)
}

// WithUnverifiedCredentialEnvironment omits provider evidence when a later
// launch layer can change the credential selection Atmos prepared.
func WithUnverifiedCredentialEnvironment(ctx context.Context) context.Context {
	defer perf.Track(nil, "auth.WithUnverifiedCredentialEnvironment")()
	return context.WithValue(ctx, unverifiedCredentialEnvironmentKey{}, true)
}

// WithCredentialEnvironmentOverrides describes a later launch layer whose keys
// are known before their values are rendered.
func WithCredentialEnvironmentOverrides(ctx context.Context, overrides map[string]string) context.Context {
	defer perf.Track(nil, "auth.WithCredentialEnvironmentOverrides")()
	return context.WithValue(ctx, credentialEnvironmentOverridesKey{}, overrides)
}

type (
	unverifiedCredentialEnvironmentKey struct{}
	credentialEnvironmentDefaultsKey   struct{}
	credentialEnvironmentOverridesKey  struct{}
	credentialEnvironmentReappliedKey  struct{}
)

// credentialPolicyEvidenceProvider is an optional identity capability that
// enriches provider evidence without changing admission or identity metadata.
type credentialPolicyEvidenceProvider interface {
	AddCredentialPolicyEvidence(*guard.CredentialsInput, types.CredentialPolicyHandoff)
}

func (m *manager) checkCredentialHandoff(ctx context.Context, identityName, delivery string, creds types.ICredentials, env map[string]string) error {
	enabled, err := guard.Enabled("credentials")
	if err != nil || !enabled {
		return err
	}
	input := guard.CredentialsInput{Delivery: delivery}
	if env == nil {
		if evidence, ok := creds.(interface {
			CredentialPolicyTarget() *types.VerifiedCredentialTarget
		}); ok {
			input.Target = evidence.CredentialPolicyTarget()
		}
	}
	if identityName != "" && !isAmbientIdentity(m.identities[identityName]) && (creds != nil || env != nil) {
		input.Identity = identityName
	}
	if m.stackInfo != nil {
		input.Component = m.stackInfo.ComponentFromArg
		input.Stack = m.stackInfo.Stack
	}
	m.addCredentialPolicyEvidence(ctx, &input, identityName, creds, env)
	return guard.Credentials(ctx, &input)
}

func (m *manager) addCredentialPolicyEvidence(ctx context.Context, input *guard.CredentialsInput, identityName string, creds types.ICredentials, env map[string]string) {
	provider, ok := m.identities[identityName].(credentialPolicyEvidenceProvider)
	if !ok || (env != nil && credentialEnvironmentUnverified(ctx)) {
		return
	}
	providerKind, err := m.GetProviderKindForIdentity(identityName)
	if err != nil {
		return
	}
	handoff := credentialPolicyHandoff(ctx, creds, env)
	handoff.RootProviderKind = providerKind
	provider.AddCredentialPolicyEvidence(input, handoff)
}

func credentialEnvironmentUnverified(ctx context.Context) bool {
	return ctx != nil && ctx.Value(unverifiedCredentialEnvironmentKey{}) == true
}

func credentialPolicyHandoff(ctx context.Context, creds types.ICredentials, env map[string]string) types.CredentialPolicyHandoff {
	handoff := types.CredentialPolicyHandoff{Credentials: creds, PreparedEnvironment: env}
	if ctx != nil && env != nil {
		handoff.EnvironmentDefaults, _ = ctx.Value(credentialEnvironmentDefaultsKey{}).(map[string]string)
		handoff.LateEnvironment, _ = ctx.Value(credentialEnvironmentOverridesKey{}).(map[string]string)
		handoff.DefaultOverridesPrepared, _ = ctx.Value(credentialEnvironmentReappliedKey{}).(func(string) bool)
	}
	return handoff
}

func isAmbientIdentity(identity types.Identity) bool {
	ambient, ok := identity.(interface{ IsAmbient() bool })
	return ok && ambient.IsAmbient()
}

// CheckPreparedCredentialEnvironment rechecks an environment when the caller
// adds overrides after preparation, before delivering it to a child.
func CheckPreparedCredentialEnvironment(ctx context.Context, authManager AuthManager, identity string, environment []string) error {
	defer perf.Track(nil, "auth.CheckPreparedCredentialEnvironment")()
	if m, ok := authManager.(*manager); ok {
		return m.checkCredentialHandoff(ctx, m.canonicalIdentityName(identity), guard.CredentialEnvironmentDelivery, nil, environListToMap(environment))
	}
	return guard.UnmanagedEnvironment(ctx)
}

// WithCredentialLaunch preserves the manager's identity for an executable
// that merges environment variables at its own launch boundary.
func WithCredentialLaunch(ctx context.Context, authManager AuthManager, identity string) context.Context {
	defer perf.Track(nil, "auth.WithCredentialLaunch")()

	if authManager == nil || identity == "" {
		return ctx
	}
	return guard.WithCredentialLaunchCheck(ctx, func(ctx context.Context, env []string) error {
		return CheckPreparedCredentialEnvironment(ctx, authManager, identity, env)
	})
}

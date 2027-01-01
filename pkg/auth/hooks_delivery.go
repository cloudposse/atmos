package auth

import (
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	authregistry "github.com/cloudposse/atmos/pkg/auth/registry"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// checkRequiredIdentityDelivery rejects environment delivery when the component run would also
// authenticate other required identities. Environment delivery hands one session to the child, and
// every identity authenticated for the run shares one auth context: a profile-delivered secondary
// would replace the primary's context, so in-process AWS calls would silently use the secondary
// profile instead of failing. A secondary identity's environment session would never reach a child.
// The check runs before any authentication so no STS exchange happens for a configuration that cannot work.
func checkRequiredIdentityDelivery(authManager types.AuthManager, primaryIdentity string) error {
	identities := authManager.GetIdentities()
	primaryName, primary, found := lookupIdentity(identities, primaryIdentity)

	var secondaries, envSecondaries []string
	for name, identity := range identities {
		// Same exclusion rule as authenticateAdditionalIdentities, so the check covers exactly the
		// identities that would authenticate.
		if !identity.Required || strings.EqualFold(name, primaryIdentity) {
			continue
		}
		secondaries = append(secondaries, name)
		if usesEnvDelivery(name, identity) {
			envSecondaries = append(envSecondaries, name)
		}
	}
	sort.Strings(secondaries)
	sort.Strings(envSecondaries)

	if found && usesEnvDelivery(primaryName, primary) && len(secondaries) > 0 {
		return errUtils.Build(errUtils.ErrEnvDeliveryWithRequiredIdentities).
			WithExplanationf("Identity %q uses credentials.delivery: env, which passes a single session, but required identities %s would also be authenticated for this run.",
				primaryName, strings.Join(secondaries, ", ")).
			WithHint("Use credentials.delivery: profile (the default) for runs that need required identities, or remove required: true from the other identities.").
			WithContext("identity", primaryName).
			Err()
	}
	if len(envSecondaries) > 0 {
		return errUtils.Build(errUtils.ErrEnvDeliveryWithRequiredIdentities).
			WithExplanationf("Required identities %s use credentials.delivery: env, but only the primary identity %q is handed to the child process.",
				strings.Join(envSecondaries, ", "), primaryIdentity).
			WithHint("Use credentials.delivery: profile (the default) on required identities so their named profiles are available.").
			WithContext("identity", primaryIdentity).
			Err()
	}
	return nil
}

// lookupIdentity resolves an identity name with the manager's rules: the exact key first, then the
// lowercased key, because configuration loading lowercases identity keys.
func lookupIdentity(identities map[string]schema.Identity, name string) (string, schema.Identity, bool) {
	if identity, ok := identities[name]; ok {
		return name, identity, true
	}
	lower := strings.ToLower(name)
	if identity, ok := identities[lower]; ok {
		return lower, identity, true
	}
	return "", schema.Identity{}, false
}

// usesEnvDelivery reports an identity configured to hand its session to the child as environment
// variables. The check asks the identity itself (see types.SessionEnvironmentDeliverer), so the shared
// auth package needs no knowledge of provider-specific delivery settings. An identity that cannot be
// constructed is left to identity validation, which reports it with a dedicated error.
func usesEnvDelivery(name string, config schema.Identity) bool {
	identity, err := authregistry.NewIdentity(name, &config)
	if err != nil {
		return false
	}
	return deliversSessionInEnvironment(identity)
}

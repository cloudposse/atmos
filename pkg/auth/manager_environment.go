package auth

import (
	"context"
	"fmt"
	"os"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/integrations"
	"github.com/cloudposse/atmos/pkg/edition"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
)

// GetEnvironmentVariables returns the environment variables for an identity
// without performing authentication. Authentication admission still applies.
func (m *manager) GetEnvironmentVariables(identityName string) (map[string]string, error) {
	defer perf.Track(nil, "auth.Manager.GetEnvironmentVariables")()
	// Resolve the name case-insensitively, as Authenticate does.
	identityName = m.canonicalIdentityName(identityName)
	if err := m.enforceAuthPolicy(context.Background(), identityName, nil); err != nil {
		return nil, err
	}
	if err := m.requireCurrentAuthentication(identityName); err != nil {
		return nil, err
	}

	// Verify identity exists.
	identity, exists := m.identities[identityName]
	if !exists {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrIdentityNotFound, fmt.Sprintf(backtickedFmt, identityName))
	}

	// Ensure the identity has access to manager for resolving provider information.
	// This builds the authentication chain and sets manager reference so the identity
	// can resolve the root provider for file-based credentials.
	// This is best-effort - if it fails, the identity will fall back to config-based resolution.
	_ = m.ensureIdentityHasManager(identityName)

	// Get environment variables from the identity.
	env, err := identity.Environment()
	if err != nil {
		return nil, fmt.Errorf("%w: failed to get environment variables: %w", errUtils.ErrAuthManager, err)
	}

	// Compose integration environment variables.
	env, err = m.composeIntegrationEnvironment(identityName, env)
	if err != nil {
		return nil, err
	}

	if err := m.checkCredentialHandoff(context.Background(), identityName, guard.CredentialEnvironmentDelivery, nil, env); err != nil {
		return nil, err
	}
	return env, nil
}

// PrepareShellEnvironment prepares environment variables for subprocess execution.
// Takes current environment list and returns it with auth credentials configured.
// This calls identity.PrepareEnvironment() internally to configure file-based credentials.
func (m *manager) PrepareShellEnvironment(ctx context.Context, identityName string, currentEnv []string) ([]string, error) {
	defer perf.Track(nil, "auth.Manager.PrepareShellEnvironment")()
	// Resolve the name case-insensitively, as Authenticate does, so `auth exec`,
	// `auth shell`, workflows, and custom-command `identity:` accept any casing.
	identityName = m.canonicalIdentityName(identityName)
	if err := m.enforceAuthPolicy(ctx, identityName, nil); err != nil {
		return nil, err
	}
	if err := m.requireCurrentAuthentication(identityName); err != nil {
		return nil, err
	}

	// Verify identity exists.
	identity, exists := m.identities[identityName]
	if !exists {
		return nil, fmt.Errorf(errFormatWithString, errUtils.ErrIdentityNotFound, fmt.Sprintf(backtickedFmt, identityName))
	}

	// Ensure the identity has access to manager for resolving provider information.
	// This is best-effort - if it fails, the identity will fall back to config-based resolution.
	_ = m.ensureIdentityHasManager(identityName)

	// Convert input environment list to map for identity.PrepareEnvironment().
	envMap := environListToMap(currentEnv)

	// Call identity.PrepareEnvironment() to configure auth credentials.
	// This is provider-specific (AWS sets AWS_SHARED_CREDENTIALS_FILE, AWS_PROFILE, etc.).
	preparedEnvMap, err := identity.PrepareEnvironment(ctx, envMap)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to prepare shell environment for identity %q: %w", errUtils.ErrAuthManager, identityName, err)
	}

	// Compose integration environment variables.
	preparedEnvMap, err = m.composeIntegrationEnvironment(identityName, preparedEnvMap)
	if err != nil {
		return nil, err
	}

	// Nested Atmos commands must use the same storage as their workflow step.
	if m.allocateCredentialFiles != nil && m.usesScopedCredentialFiles(identityName) {
		preparedEnvMap[AuthExecCredentialFilesBasePathEnv] = m.credentialFilesBasePath
	}

	if err := m.checkCredentialHandoff(ctx, identityName, guard.CredentialEnvironmentDelivery, nil, preparedEnvMap); err != nil {
		return nil, err
	}

	// Convert map back to list for subprocess execution.
	return mapToEnvironList(preparedEnvMap), nil
}

// kubeconfigOrderBehavior is the edition transition that puts the kubeconfig files of an
// identity's integrations ahead of an inherited KUBECONFIG. Earlier editions append them.
const kubeconfigOrderBehavior = "auth.integrations.kubeconfig_order"

// integrationKubeconfigFirst reports whether the integrations' kubeconfig files go ahead of the
// paths already in the environment. Projects pinned to an edition before the
// `auth.integrations.kubeconfig_order` transition keep the earlier order, in which an inherited
// KUBECONFIG stays first. An invalid pin returns an error.
func (m *manager) integrationKubeconfigFirst() (bool, error) {
	pin := ""
	if m.config != nil {
		pin = m.config.Edition
	}
	return edition.BehaviorChanged(pin, kubeconfigOrderBehavior)
}

// composeIntegrationEnvironment collects environment variables from all integrations
// linked to the identity and composes them into the base environment.
func (m *manager) composeIntegrationEnvironment(identityName string, base map[string]string) (map[string]string, error) {
	defer perf.Track(nil, "auth.Manager.composeIntegrationEnvironment")()

	linkedIntegrations := m.findIntegrationsForIdentity(identityName, false)
	if len(linkedIntegrations) == 0 {
		return base, nil
	}

	integrationsFirst, gateErr := m.integrationKubeconfigFirst()
	if gateErr != nil {
		return nil, gateErr
	}

	// Collect the integrations' variables first, in integration name order, then
	// place them over the base in one step (see overlayIntegrationEnvironment).
	var collected map[string]string
	for _, integrationName := range linkedIntegrations {
		integrationConfig, exists := m.config.Integrations[integrationName]
		if !exists {
			continue
		}

		integration, err := integrations.Create(&integrations.IntegrationConfig{
			Name:        integrationName,
			Config:      &integrationConfig,
			Realm:       m.realm.Value,
			RealmSource: m.integrationRealmSource(),
		})
		if err != nil {
			log.Debug("Failed to create integration for environment", "integration", integrationName, "error", err)
			continue
		}

		vars, err := integration.Environment()
		if err != nil {
			log.Debug("Failed to get integration environment", "integration", integrationName, "error", err)
			continue
		}

		if !integrationsFirst {
			// Editions before the transition: each integration's paths follow the
			// paths already in the environment, the inherited ones included.
			base = composeEnvironmentVariables(base, vars)
			continue
		}

		collected = composeEnvironmentVariables(collected, vars)
	}

	if !integrationsFirst {
		return base, nil
	}

	return overlayIntegrationEnvironment(base, collected), nil
}

// isKubeconfigListKey reports whether key holds a list of kubeconfig paths.
func isKubeconfigListKey(key string) bool {
	return key == "KUBECONFIG" || key == "KUBE_CONFIG_PATH"
}

// overlayIntegrationEnvironment places the variables collected from an identity's
// integrations over base.
//
// For KUBECONFIG and KUBE_CONFIG_PATH the integrations' paths go first and the
// paths already in base follow them. Kubernetes clients take the current context,
// and any cluster, user or context name defined more than once, from the first
// file in the list. With an inherited KUBECONFIG first, a shell that exported one
// for another cluster would keep that cluster selected under the identity. The
// inherited paths stay in the list, so their other contexts remain available.
//
// All other keys use last-write-wins, as before.
func overlayIntegrationEnvironment(base, integrationVars map[string]string) map[string]string {
	if base == nil {
		base = make(map[string]string)
	}

	for key, value := range integrationVars {
		if isKubeconfigListKey(key) {
			base[key] = prependPathList(base[key], value)
		} else {
			base[key] = value
		}
	}

	return base
}

// composeEnvironmentVariables merges additions into base. It combines the
// variables of one integration with those of the integrations before it.
// KUBECONFIG and KUBE_CONFIG_PATH values are colon-separated with deduplication,
// in integration name order (see findIntegrationsForIdentity).
// All other keys use last-write-wins.
func composeEnvironmentVariables(base, additions map[string]string) map[string]string {
	if base == nil {
		base = make(map[string]string)
	}

	for key, value := range additions {
		if isKubeconfigListKey(key) {
			base[key] = appendPathList(base[key], value)
		} else {
			base[key] = value
		}
	}

	return base
}

// appendPathList appends a path to a path list (colon-separated) with deduplication.
func appendPathList(existing, newPath string) string {
	if existing == "" {
		return newPath
	}
	if newPath == "" {
		return existing
	}

	// Check for duplicates.
	sep := string(os.PathListSeparator)
	parts := strings.Split(existing, sep)
	for _, part := range parts {
		if part == newPath {
			return existing
		}
	}

	return existing + sep + newPath
}

// prependPathList puts newPaths (one path or a list) ahead of the paths in
// existing. A path present in both appears once, in its newPaths position.
func prependPathList(existing, newPaths string) string {
	if existing == "" {
		return newPaths
	}
	if newPaths == "" {
		return existing
	}

	sep := string(os.PathListSeparator)
	seen := make(map[string]bool)
	var merged []string
	for _, list := range []string{newPaths, existing} {
		for _, part := range strings.Split(list, sep) {
			if part == "" || seen[part] {
				continue
			}
			seen[part] = true
			merged = append(merged, part)
		}
	}

	return strings.Join(merged, sep)
}

// environListToMap converts environment variable list to map.
// Input: ["KEY=value", "FOO=bar"]
// Output: {"KEY": "value", "FOO": "bar"}.
// Keys are canonicalized via envpkg.CanonicalEnvKey so case-variant spellings of the
// same variable (e.g. Windows' native "Path" vs. Atmos's own "PATH") collapse into a
// single map entry instead of coexisting as two — which, once round-tripped back to a
// slice by mapToEnvironList, would leave the winner dependent on Go's randomized map
// iteration order rather than a deterministic merge.
func environListToMap(envList []string) map[string]string {
	envMap := make(map[string]string, len(envList))
	for _, envVar := range envList {
		if idx := strings.IndexByte(envVar, '='); idx >= 0 {
			key := envVar[:idx]
			value := envVar[idx+1:]
			envMap[envpkg.CanonicalEnvKey(key)] = value
		}
	}
	return envMap
}

// mapToEnvironList converts environment variable map to list.
// Input: {"KEY": "value", "FOO": "bar"}
// Output: ["KEY=value", "FOO=bar"].
func mapToEnvironList(envMap map[string]string) []string {
	envList := make([]string, 0, len(envMap))
	for key, value := range envMap {
		envList = append(envList, fmt.Sprintf("%s=%s", key, value))
	}
	return envList
}

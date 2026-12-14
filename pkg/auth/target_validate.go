package auth

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	targetAuthIdentityKey   = "identity"
	targetAuthIdentitiesKey = "identities"
	targetAuthDefaultKey    = "default"
)

// targetAuthKeys are the shared auth sections supported by targets, plus the
// identity shorthand. Targets require a selected identity; the component-only
// require_identity option is not supported here.
var targetAuthKeys = map[string]bool{
	targetAuthIdentityKey:   true,
	targetAuthIdentitiesKey: true,
	"providers":             true,
	"integrations":          true,
	"console":               true,
	"logs":                  true,
	"keyring":               true,
	"realm":                 true,
}

// warnTargetAuthBypass reports that disabled authentication ignores a target's identity.
// It is a variable so tests can observe the warning without capturing terminal output.
var warnTargetAuthBypass = func(message string) { ui.Warning(message) }

// bypassWarnings records which targets already produced a bypass warning, so a
// target resolved several times in one run is reported once.
var bypassWarnings sync.Map

// targetAuthError starts an error for a target's auth scope carrying the target,
// component and stack the user needs to locate the configuration.
func targetAuthError(options *TargetAuthOptions, base error) *errUtils.ErrorBuilder {
	builder := errUtils.Build(base)
	if options.TargetName != "" {
		builder = builder.WithContext("target", options.TargetName)
	}
	if info := options.Info; info != nil {
		if component := targetComponentName(options); component != "" {
			builder = builder.WithContext("component", component)
		}
		if info.Stack != "" {
			builder = builder.WithContext("stack", info.Stack)
		}
	}
	return builder
}

// targetComponentName returns the component the target belongs to.
func targetComponentName(options *TargetAuthOptions) string {
	if options.Info == nil {
		return ""
	}
	if options.Info.ComponentFromArg != "" {
		return options.Info.ComponentFromArg
	}
	return options.Info.Component
}

// noIdentityError reports a target auth block that selected no identity.
func noIdentityError(options *TargetAuthOptions, requested string, cause error) error {
	explanation := "The target's `auth` block neither names an identity nor marks one `default: true`, and no default identity is inherited."
	if requested == cfg.IdentityFlagSelectValue {
		explanation = "The identity prompt did not produce an identity for this target."
	}
	return targetAuthError(options, errUtils.ErrProvisionTargetAuthNoIdentity).
		WithCause(cause).
		WithExplanation(explanation).
		WithHint("Set `auth.identity: <name>` on the target, mark one of its `auth.identities` `default: true`, or pass `--identity=<name>`.").
		Err()
}

// validateTargetAuthBlock checks a target's raw `auth` value strictly: a typo or
// an unselected identity must fail loudly rather than run as the component's identity.
func validateTargetAuthBlock(options *TargetAuthOptions, raw any) (map[string]any, error) {
	block, ok := raw.(map[string]any)
	if !ok {
		return nil, targetAuthError(options, errUtils.ErrProvisionTargetAuthInvalid).
			WithCause(errUtils.ErrInvalidAuthConfig).
			WithExplanationf("A target's `auth` value must be a mapping, but it is %T.", raw).
			WithHint("Write the block as `auth: {identity: <name>}` or `auth: {identities: {<name>: {default: true}}}`.").
			Err()
	}
	if err := rejectUnknownTargetAuthKeys(options, block); err != nil {
		return nil, err
	}
	if len(block) == 0 {
		return block, nil
	}
	if err := validateTargetAuthIdentities(options, block); err != nil {
		return nil, err
	}
	return block, nil
}

// rejectUnknownTargetAuthKeys fails on a key a target auth block does not support.
func rejectUnknownTargetAuthKeys(options *TargetAuthOptions, block map[string]any) error {
	var unknown []string
	for key := range block {
		if !targetAuthKeys[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	supported := make([]string, 0, len(targetAuthKeys))
	for key := range targetAuthKeys {
		supported = append(supported, key)
	}
	sort.Strings(supported)
	return targetAuthError(options, errUtils.ErrProvisionTargetAuthUnknownKey).
		WithCause(errUtils.ErrInvalidAuthConfig).
		WithExplanationf("The target's `auth` block has unsupported key(s): %s. An unrecognized key is ignored by the authenticator, so the target would silently run as the component's identity.", strings.Join(unknown, ", ")).
		WithHintf("Supported keys are: %s. Check the spelling, for example `identity` rather than `identitty`.", strings.Join(supported, ", ")).
		Err()
}

// validateTargetAuthIdentities checks the identity selection a target's own block makes.
func validateTargetAuthIdentities(options *TargetAuthOptions, block map[string]any) error {
	if err := validateTargetIdentityName(options, block); err != nil {
		return err
	}
	rawIdentities, exists := block[targetAuthIdentitiesKey]
	if !exists || rawIdentities == nil {
		return nil
	}
	identities, ok := rawIdentities.(map[string]any)
	if !ok {
		return targetAuthError(options, errUtils.ErrProvisionTargetAuthInvalid).
			WithCause(errUtils.ErrInvalidAuthConfig).
			WithExplanationf("`auth.identities` must be a mapping of identity names, but it is %T.", rawIdentities).
			Err()
	}
	defaults := defaultIdentityNames(identities)
	if len(defaults) > 1 {
		return targetAuthError(options, errUtils.ErrProvisionTargetAuthInvalid).
			WithCause(errUtils.ErrMultipleDefaultIdentities).
			WithExplanationf("The target's `auth.identities` marks several identities `default: true`: %s.", strings.Join(defaults, ", ")).
			WithHint("Keep `default: true` on exactly one identity, or select one with `auth.identity`.").
			Err()
	}
	return requireTargetIdentitySelected(options, block, identities, defaults)
}

// validateTargetIdentityName checks that a present `auth.identity` is a nonempty string.
func validateTargetIdentityName(options *TargetAuthOptions, block map[string]any) error {
	raw, exists := block[targetAuthIdentityKey]
	if !exists {
		return nil
	}
	if name, ok := raw.(string); ok && name != "" {
		return nil
	}
	return targetAuthError(options, errUtils.ErrProvisionTargetAuthInvalid).
		WithCause(errUtils.ErrInvalidAuthConfig).
		WithExplanation("`auth.identity` names the identity the target authenticates as, so it must be a nonempty string.").
		WithHint("Set `auth.identity` to the name of a defined identity, or remove the key to use the component's identity.").
		Err()
}

// requireTargetIdentitySelected rejects identities a target declares without selecting any of them,
// unless the caller's explicit --identity makes the selection.
func requireTargetIdentitySelected(options *TargetAuthOptions, block, identities map[string]any, defaults []string) error {
	_, hasIdentity := block[targetAuthIdentityKey]
	explicitRequest := cfg.NormalizeIdentityValue(options.RequestedIdentity) != "" && !options.DeclaredIdentityWins
	if len(identities) == 0 || len(defaults) > 0 || hasIdentity || explicitRequest {
		return nil
	}
	names := make([]string, 0, len(identities))
	for name := range identities {
		names = append(names, name)
	}
	sort.Strings(names)
	return targetAuthError(options, errUtils.ErrProvisionTargetAuthNoIdentity).
		WithCause(errUtils.ErrInvalidAuthConfig).
		WithExplanationf("The target's `auth.identities` declares %s but none is marked `default: true`, and `auth.identity` is not set, so nothing selects an identity for this target.", strings.Join(names, ", ")).
		WithHintf("Add `default: true` under `auth.identities.%s`, or set `auth.identity: %s` on the target.", names[0], names[0]).
		Err()
}

// defaultIdentityNames returns the sorted names of identities marked `default: true`.
func defaultIdentityNames(identities map[string]any) []string {
	var names []string
	for name, raw := range identities {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if isDefault, _ := entry[targetAuthDefaultKey].(bool); isDefault {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// declaredTargetIdentity returns the identity a target's own auth block selects,
// either by name (`identity`) or as the single `default: true` identity it declares.
func declaredTargetIdentity(block map[string]any) string {
	if name, ok := block[targetAuthIdentityKey].(string); ok && name != "" {
		return name
	}
	identities, _ := block[targetAuthIdentitiesKey].(map[string]any)
	if defaults := defaultIdentityNames(identities); len(defaults) > 0 {
		return defaults[0]
	}
	return ""
}

// warnTargetIdentityBypassed tells the user that disabled authentication ignores
// the identity a target declares. Each target is reported once per process.
func warnTargetIdentityBypassed(options *TargetAuthOptions) {
	block, _ := options.TargetConfig[cfg.AuthSectionName].(map[string]any)
	declared := declaredTargetIdentity(block)
	if declared == "" {
		return
	}
	stack := ""
	if options.Info != nil {
		stack = options.Info.Stack
	}
	key := strings.Join([]string{stack, targetComponentName(options), options.TargetName, declared}, "\x00")
	if _, seen := bypassWarnings.LoadOrStore(key, true); seen {
		return
	}
	subject := "A provision target"
	if options.TargetName != "" {
		subject = fmt.Sprintf("Provision target %q", options.TargetName)
	}
	warnTargetAuthBypass(fmt.Sprintf("%s declares identity %q, but Atmos authentication is disabled (--identity=false or ATMOS_IDENTITY=false), so the AWS SDK default credential chain is used instead.", subject, declared))
}

// validateDeclaredTargetIdentity rejects a target identity that no auth scope
// defines, so a dry run fails the same way the real run does when it cannot
// find the identity. The check applies only when the target's own declaration
// is the identity that will be used: an explicit --identity replaces it unless
// the declared identity wins, and disabled authentication ignores it. Only dry runs
// check, because a real run authenticates and can recover, for example by offering
// the profile that defines the identity.
func validateDeclaredTargetIdentity(options *TargetAuthOptions, block map[string]any) error {
	declared := declaredTargetIdentity(block)
	if !options.DryRun || !declaredTargetIdentityApplies(options, declared) {
		return nil
	}
	merged, err := mergeTargetAuthScopes(options)
	if err != nil {
		return targetAuthError(options, errUtils.ErrProvisionTargetAuthInvalid).WithCause(err).Err()
	}
	if hasIdentityNamed(merged.Identities, declared) {
		return nil
	}
	return targetAuthError(options, errUtils.ErrProvisionTargetAuthFailed).
		WithCause(fmt.Errorf(errUtils.ErrWrapWithNameFormat, errUtils.ErrIdentityNotFound, declared)).
		WithExplanationf("The target's `auth` block selects identity %q, but no identity with that name is defined.", declared).
		WithHint("Define the identity under `auth.identities` in atmos.yaml or the stack, or correct the identity name in the target's `auth` block.").
		WithContext("identity", declared).
		Err()
}

// declaredTargetIdentityApplies reports whether the target's declared identity
// is the one that will be used, so it must be defined in an auth scope. It does
// not apply when nothing is declared, the auth context is missing, authentication
// is disabled, or an explicit --identity replaces the declaration.
func declaredTargetIdentityApplies(options *TargetAuthOptions, declared string) bool {
	if declared == "" || options.AtmosConfig == nil || options.Info == nil || options.Info.AuthDisabled {
		return false
	}
	requested := cfg.NormalizeIdentityValue(options.RequestedIdentity)
	if requested == cfg.IdentityFlagDisabledValue {
		return false
	}
	return requested == "" || options.DeclaredIdentityWins
}

// mergeTargetAuthScopes merges the global, component and target auth scopes in
// that order, the same layering the real run resolves the identity from.
func mergeTargetAuthScopes(options *TargetAuthOptions) (*schema.AuthConfig, error) {
	merged, err := MergeComponentAuthFromConfig(&options.AtmosConfig.Auth, options.Info.ComponentSection, options.AtmosConfig, cfg.AuthSectionName)
	if err != nil {
		return nil, err
	}
	return MergeComponentAuthFromConfig(merged, options.TargetConfig, options.AtmosConfig, cfg.AuthSectionName)
}

// hasIdentityNamed reports whether identities contains name, compared
// case-insensitively. Names are folded with ToLower, the normalization the
// identity resolver uses, so a name resolves here exactly when it resolves there.
func hasIdentityNamed(identities map[string]schema.Identity, name string) bool {
	lowered := strings.ToLower(name)
	for key := range identities {
		if strings.ToLower(key) == lowered {
			return true
		}
	}
	return false
}

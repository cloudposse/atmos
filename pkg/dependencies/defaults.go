package dependencies

import (
	"fmt"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
)

// defaultsRequest describes the run an environment is built for. The
// toolchain.install policy decides how the project's .tool-versions manifest is
// applied to it (see manifestUseFor).
type defaultsRequest struct {
	// installedOnly prepares the shared command baseline without downloading tools,
	// regardless of the policy used later by a scoped execution environment.
	installedOnly bool
	// workflow marks a workflow run. Workflows declare every manifest tool, so
	// they install all of it under the declared and auto policies.
	workflow bool
	// selected lists the bare executable names the run needs (for example
	// "terraform" or "tofu"). Empty for workflows, commands, and hooks.
	selected []string
}

// manifestUse says what a run does with the .tool-versions manifest.
type manifestUse int

const (
	// The manifestPresentOnly use adds manifest tools that are already installed
	// and never installs any.
	manifestPresentOnly manifestUse = iota
	// The manifestSelected use installs the manifest tools the run selects and
	// adds the other manifest tools only when they are already installed.
	manifestSelected
	// The manifestInstallAll use installs every usable manifest entry.
	manifestInstallAll
)

// planRequest is a defaultsRequest after the install policy has been applied.
type planRequest struct {
	use      manifestUse
	selected []string
}

// toolPlan is the result of overlaying the manifest on explicit dependencies.
type toolPlan struct {
	// install holds explicit dependencies plus manifest tools the policy installs.
	// These are handed to the installer, which downloads any that are missing.
	install map[string]string
	// present holds manifest tools that are already installed. They only
	// contribute to PATH and resolved binaries and are never installed.
	present map[string]string
}

// manifestUseFor maps the install policy and run kind to the manifest handling.
//
//	never:    manifest tools are PATH-only; nothing is installed.
//	declared: workflows install every manifest tool; other runs use installed manifest tools.
//	auto:     workflows install every manifest tool; other runs install what they select.
//	always:   every run installs every manifest tool.
func manifestUseFor(policy schema.ToolchainInstall, workflow bool) manifestUse {
	switch policy {
	case schema.ToolchainInstallNever:
		return manifestPresentOnly
	case schema.ToolchainInstallAlways:
		return manifestInstallAll
	case schema.ToolchainInstallDeclared:
		if workflow {
			return manifestInstallAll
		}
		return manifestPresentOnly
	default:
		if workflow {
			return manifestInstallAll
		}
		return manifestSelected
	}
}

// ForInstalledProjectTools builds the baseline inherited by every Atmos command.
// It exposes only installed versions selected by the project manifest, regardless
// of the installation policy. Scoped environments overlay explicit dependencies
// and apply their installation policy separately.
func ForInstalledProjectTools(atmosConfig *schema.AtmosConfiguration, opts ...envOption) (*ToolchainEnvironment, error) {
	defer perf.Track(atmosConfig, "dependencies.ForInstalledProjectTools")()

	return newEnvironmentWithDefaults(atmosConfig, nil, defaultsRequest{installedOnly: true}, opts...)
}

// newEnvironmentWithDefaults overlays resolved explicit dependencies on the
// project's tool versions according to toolchain.install. Defaults never
// constrain explicit dependencies, and they are best-effort: entries that cannot
// be used are skipped instead of aborting the run.
func newEnvironmentWithDefaults(
	atmosConfig *schema.AtmosConfiguration,
	explicit map[string]string,
	req defaultsRequest,
	opts ...envOption,
) (*ToolchainEnvironment, error) {
	defer perf.Track(atmosConfig, "dependencies.newEnvironmentWithDefaults")()

	policy, err := InstallPolicy(atmosConfig)
	if err != nil {
		return nil, err
	}
	use := manifestUseFor(policy, req.workflow)
	if req.installedOnly {
		use = manifestPresentOnly
	}
	manifest, err := LoadToolVersionsDependencies(atmosConfig)
	if err != nil {
		return nil, err
	}

	cfg := &envConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	ids := newToolIdentity(atmosConfig, cfg)
	ids.localOnly = req.installedOnly || policy == schema.ToolchainInstallNever
	plan, err := planToolDefaults(manifest, explicit, planRequest{use: use, selected: req.selected}, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to overlay tool defaults: %w", err)
	}
	if policy == schema.ToolchainInstallNever {
		if err := requireInstalled(plan, ids); err != nil {
			return nil, err
		}
	}
	return newEnvironmentWithPresent(atmosConfig, plan.install, plan.present, append(opts, ids.withInstalledSelections)...)
}

// planToolDefaults decides which manifest entries are installed, which are
// PATH-only, and which are dropped. Neither input map is mutated, including when
// the installer later resolves version ranges in the returned install map.
func planToolDefaults(manifest, explicit map[string]string, req planRequest, ids *toolIdentity) (*toolPlan, error) {
	install, err := ids.mergeScope(nil, explicit)
	if err != nil {
		return nil, err
	}
	plan := &toolPlan{install: install, present: map[string]string{}}
	usable := usableDefaults(manifest)
	for tool := range install {
		delete(usable, tool)
	}
	if len(usable) == 0 {
		return plan, nil
	}
	hosts := ids.hostIdentities(usable, install)
	overridden, err := explicitIdentities(install, ids, hosts)
	if err != nil {
		return nil, err
	}
	groups, err := groupDefaults(usable, overridden, ids, req, hosts)
	if err != nil {
		return nil, err
	}

	for i := range groups {
		group := &groups[i]
		needsSelected := req.use == manifestSelected || group.version == toolchain.VersionSystem
		if req.use == manifestInstallAll || (needsSelected && ids.groupSelected(group, req.selected)) {
			// A provisioning run binds its own concrete version and catalog source.
			delete(ids.localIDs, group.key())
			plan.install[group.key()] = group.version
			continue
		}
		if version, ok := ids.installedKey(group.key(), group.identity, group.version); ok {
			plan.present[group.key()] = version
		}
	}
	return plan, nil
}

// explicitIdentities resolves every explicit dependency to its owner/repo
// identity so manifest entries for the same tool can be dropped. Explicit
// dependencies stay strict: a resolution failure is an error.
func explicitIdentities(explicit map[string]string, ids *toolIdentity, hosts map[string]string) (map[string]bool, error) {
	identities := make(map[string]bool, len(explicit))
	for tool := range explicit {
		raw, _, _ := ids.declarationIdentity(tool, explicit[tool])
		if id, ok := hosts[raw]; ok {
			identities[id] = true
			identities[raw] = true
			continue
		}
		id, err := ids.identity(tool, explicit[tool], ids.localOnly)
		if err != nil {
			return nil, fmt.Errorf("resolve dependency %q: %w", tool, err)
		}
		identities[id] = true
		identities[raw] = true
	}
	return identities, nil
}

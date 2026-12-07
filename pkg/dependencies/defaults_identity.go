package dependencies

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Masterminds/semver/v3"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

// toolIdentity maps tool names to their owner/repo identity and answers
// "is this tool installed" questions. Resolution is offline-first: configured
// aliases, built-in aliases, and the owner/repo form never touch the registry.
// The registry-backed resolver is created lazily, only for bare names that the
// offline rules cannot place.
type toolIdentity struct {
	localOnly        bool
	installedSystems map[string]*toolchain.SystemSelection
	localIDs         map[string]string
	aliases          map[string]string
	resolve          func(tool string) (owner, repo string, err error)
	find             func(owner, repo, version string, binaryName ...string) (string, error)
	list             func(owner, repo string) ([]string, error)
	locator          *toolchain.Installer
	config           *schema.AtmosConfiguration
}

// newToolIdentity combines configured aliases with injectable tool and installed-version lookups.
func newToolIdentity(atmosConfig *schema.AtmosConfiguration, cfg *envConfig) *toolIdentity {
	ids := &toolIdentity{config: atmosConfig, resolve: cfg.resolveFunc, find: cfg.findBinaryPath, list: cfg.listInstalled}
	if atmosConfig != nil {
		ids.aliases = atmosConfig.Toolchain.Aliases
	}
	return ids
}

// installer lazily creates the locator for registry resolution and installed-version lookups.
func (t *toolIdentity) installer() *toolchain.Installer {
	if t.locator == nil {
		t.locator = toolchain.NewInstallerForConfig(t.config)
	}
	return t.locator
}

// splitOwnerRepo parses "owner/repo" exactly.
func splitOwnerRepo(name string) (owner, repo string, ok bool) {
	if registry.IsNamedMiseLocator(name) {
		return "", "", false
	}
	parts := strings.Split(name, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// offline resolves a tool name to "owner/repo" without registry access, using
// configured aliases, then built-in aliases, then the owner/repo form.
func (t *toolIdentity) offline(tool string) (string, bool) {
	name := tool
	if target, ok := t.aliases[name]; ok && !registry.IsNamedMiseLocator(name) {
		name = target
	}
	if target, ok := toolchain.BuiltinAliases[name]; ok {
		name = target
	}
	owner, repo, ok := splitOwnerRepo(name)
	if !ok {
		return "", false
	}
	return owner + "/" + repo, true
}

// identity resolves a tool name to "owner/repo", trying the offline rules first
// and the registry-backed resolver second.
func (t *toolIdentity) identity(tool, version string, localOnly bool) (string, error) {
	target, system, err := t.declarationIdentity(tool)
	if err != nil {
		return "", err
	}
	if _, _, ok := splitOwnerRepo(target); ok {
		return target, nil
	}
	if system {
		return target, nil
	}
	if localOnly && t.resolve == nil {
		owner, repo, err := t.installer().ResolveInstalledIdentity(tool, version)
		if err != nil {
			return "", err
		}
		id := owner + "/" + repo
		if t.localIDs == nil {
			t.localIDs = make(map[string]string)
		}
		t.localIDs[tool] = id
		return id, nil
	}
	var owner, repo string
	if t.resolve == nil {
		owner, repo, err = t.installer().ParseToolSpecWithVersion(tool, version)
	} else {
		owner, repo, err = t.resolve(tool)
	}
	if err != nil {
		return "", err
	}
	return owner + "/" + repo, nil
}

// installedVersion reports the installed version of the tool that satisfies the
// requested version, and whether there is one. A concrete version must be on
// disk exactly. A constraint (for example `~>1.9.0`) resolves to the highest
// installed version that satisfies it. Nothing is ever downloaded.
func (t *toolIdentity) installedKey(key, id, version string) (string, bool) {
	s, err := toolchain.ResolveInstalledSystem(context.Background(), t.config, key, version)
	if err != nil {
		return "", false
	}
	if s != nil {
		if t.installedSystems == nil {
			t.installedSystems = make(map[string]*toolchain.SystemSelection)
		}
		t.installedSystems[key] = s
		return version, s.Ready
	}
	return t.installedVersion(id, version)
}

func (t *toolIdentity) installedVersion(identity, version string) (string, bool) {
	owner, repo, ok := splitOwnerRepo(identity)
	if !ok {
		return "", false
	}
	if isConstraint(version) {
		version, ok = t.highestInstalledMatch(owner, repo, version)
		if !ok {
			return "", false
		}
	}
	if t.find == nil {
		t.find = t.installer().FindBinaryPath
	}
	if _, err := t.find(owner, repo, version); err != nil {
		return "", false
	}
	return version, true
}

// highestInstalledMatch returns the highest installed version of owner/repo that
// satisfies the constraint.
func (t *toolIdentity) highestInstalledMatch(owner, repo, constraint string) (string, bool) {
	parsed, err := semver.NewConstraint(constraint)
	if err != nil {
		return "", false
	}
	if t.list == nil {
		t.list = t.installer().ListInstalledVersions
	}
	installed, err := t.list(owner, repo)
	if err != nil {
		return "", false
	}
	match, err := highestMatch(installed, parsed)
	if err != nil {
		return "", false
	}
	return match, true
}

// groupSelected reports whether any manifest key in the group matches any of the
// selected executables.
func (t *toolIdentity) groupSelected(group *defaultGroup, selected []string) bool {
	for _, exe := range selected {
		for _, key := range group.keys {
			if t.keyMatchesExecutable(key, exe) {
				return true
			}
		}
	}
	return false
}

// keyMatchesExecutable decides whether manifest key k provides executable c.
// Rules, in order, none of which need the network:
//  1. k == c.
//  2. c maps through configured or built-in aliases to an owner/repo equal to k
//     or to k's own alias target (tofu -> opentofu/opentofu).
//  3. k resolves to owner/repo and repo == c (hashicorp/terraform provides terraform).
func (t *toolIdentity) keyMatchesExecutable(key, exe string) bool {
	if id, _, err := t.declarationIdentity(key); err == nil && filepath.Base(id) == exe {
		return true
	}
	if strings.TrimPrefix(key, "system:") == exe {
		return true
	}
	keyID, keyOK := t.offline(key)
	if exeID, exeOK := t.offline(exe); exeOK && (exeID == key || (keyOK && exeID == keyID)) {
		return true
	}
	if keyOK {
		_, repo, _ := splitOwnerRepo(keyID)
		return repo == exe
	}
	return false
}

// isPathLike reports whether an executable names a file location rather than a
// bare command.
func isPathLike(executable string) bool {
	return filepath.IsAbs(executable) || strings.ContainsAny(executable, `/\`)
}

// normalizeExecutable strips a Windows ".exe" suffix so "tofu.exe" matches "tofu".
func normalizeExecutable(executable string) string {
	if strings.EqualFold(filepath.Ext(executable), ".exe") {
		return strings.TrimSuffix(executable, filepath.Ext(executable))
	}
	return executable
}

func (t *toolIdentity) withInstalledSelections(cfg *envConfig) {
	cfg.localIDs = t.localIDs
	cfg.installedSystems = t.installedSystems
}

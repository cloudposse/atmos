package dependencies

import (
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/toolchain"
)

const (
	refVersionPrefix  = "ref:"
	pathVersionPrefix = "path:"

	// The logKeyTool constant is the structured log and error context key naming a tool.
	logKeyTool = "tool"
)

// constraintOperatorTokens are bare comparison operators. A manifest line such as
// `terraform ~> 1.9.0` (with a space) parses into the version token `~>`.
var constraintOperatorTokens = map[string]bool{
	"~>": true, ">=": true, "<=": true, ">": true, "<": true,
	"=": true, "^": true, "~": true, "!=": true,
}

// defaultGroup is the set of manifest keys that identify one tool.
type defaultGroup struct {
	identity  string
	systemKey string
	// keys are the manifest keys, sorted. The first is the representative key
	// handed to the installer.
	keys    []string
	version string
}

// key returns the first sorted manifest key as the group's deterministic representative.
func (g *defaultGroup) key() string {
	if g.systemKey != "" {
		return g.systemKey
	}
	return g.keys[0]
}

// sortedKeys returns the keys of m in sorted order for deterministic output.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// usableDefaults drops manifest entries that cannot be applied as project
// defaults: `ref:` and `path:` versions, and bare operator tokens.
// Dropped entries are logged and never abort a run.
func usableDefaults(manifest map[string]string) map[string]string {
	usable := make(map[string]string, len(manifest))
	for _, tool := range sortedKeys(manifest) {
		version := strings.TrimSpace(manifest[tool])
		switch {
		case strings.HasPrefix(version, refVersionPrefix), strings.HasPrefix(version, pathVersionPrefix):
			log.Debug("Skipping .tool-versions entry: version is not an installable release", logKeyTool, tool, "version", version)
		case constraintOperatorTokens[version]:
			log.Warn("Skipping .tool-versions entry: the version is a bare constraint operator. Remove the space between the operator and the version (for example `~>1.9.0`)",
				logKeyTool, tool, "version", version)
		default:
			usable[tool] = version
		}
	}
	return usable
}

// groupDefaults collapses manifest entries that identify the same tool. Entries
// whose tool cannot be resolved, or that an explicit dependency overrides, are
// skipped. The same tool pinned to two different versions is an error.
func groupDefaults(usable map[string]string, overridden map[string]bool, ids *toolIdentity, req planRequest, hosts map[string]string) ([]defaultGroup, error) {
	byIdentity := make(map[declarationID]int, len(usable))
	var groups []defaultGroup
	for _, tool := range sortedKeys(usable) {
		id, system := ids.defaultIdentity(tool, usable[tool], req, hosts, overridden)
		if id == "" {
			continue
		}
		version := usable[tool]
		key := declarationID{name: id, path: version == toolchain.VersionSystem}
		idx, seen := byIdentity[key]
		if !seen {
			byIdentity[key] = len(groups)
			groups = append(groups, defaultGroup{identity: id, version: version})
			idx = len(groups) - 1
		}
		if err := groups[idx].add(tool, version, system); err != nil {
			return nil, err
		}
	}
	return groups, nil
}

// versionConflictError reports two manifest entries that name the same tool with
// different versions.
func versionConflictError(identity, firstKey, firstVersion, secondKey, secondVersion string) error {
	return errUtils.Build(errUtils.ErrToolVersionsConflict).
		WithExplanationf("The .tool-versions entries `%s %s` and `%s %s` both identify %s.", firstKey, firstVersion, secondKey, secondVersion, identity).
		WithHintf("Keep a single entry for %s in .tool-versions, or pin the same version in both `%s` and `%s`", identity, firstKey, secondKey).
		WithContext(logKeyTool, identity).
		WithContext("entries", firstKey+", "+secondKey).
		Err()
}

// Host-only declarations can use their declared names. A different native selector
// needs a catalog comparison before the two can be treated as equivalent.
func (ids *toolIdentity) hostIdentities(manifest, explicit map[string]string) map[string]string {
	versions := make(map[string]string)
	nativeNames := make(map[string]bool)
	for _, scope := range []map[string]string{manifest, explicit} {
		for _, tool := range sortedKeys(scope) {
			raw, system, err := ids.declarationIdentity(tool, scope[tool])
			if err != nil {
				continue
			}
			if system {
				versions[raw] = scope[tool]
			} else if scope[tool] != toolchain.VersionSystem {
				nativeNames[raw] = true
			}
		}
	}
	for name := range versions {
		delete(nativeNames, name)
	}
	hosts := make(map[string]string, len(versions))
	for name, version := range versions {
		hosts[name] = ids.hostIdentity(name, version, len(nativeNames) > 0)
	}
	return hosts
}

func (ids *toolIdentity) hostIdentity(name, version string, compareNative bool) string {
	if _, _, canonical := splitOwnerRepo(name); canonical || !compareNative {
		return name
	}
	if id, err := ids.nativeIdentity(name, version, ids.localOnly); err == nil {
		return id
	}
	return name
}

func (ids *toolIdentity) defaultIdentity(tool, version string, req planRequest, hosts map[string]string, overridden map[string]bool) (string, bool) {
	raw, system, err := ids.declarationIdentity(tool, version)
	if err != nil || overridden[raw] {
		return "", false
	}
	id, host := hosts[raw]
	if !host {
		if req.use == manifestInstallAll {
			id, err = ids.identity(tool, version, false)
		} else {
			id, err = ids.discoverIdentity(tool, version, req.use == manifestSelected && len(req.selected) > 0)
		}
	}
	if err != nil {
		log.Debug("Skipping .tool-versions entry: tool cannot be resolved", logKeyTool, tool, "error", err)
		return "", false
	}
	if overridden[id] {
		log.Debug("Skipping .tool-versions entry: overridden by an explicit dependency", logKeyTool, tool)
		return "", false
	}
	return id, system
}

func (g *defaultGroup) add(tool, version string, system bool) error {
	if g.version != version {
		compatible, err := compatibleVersion(g.version, version)
		if err != nil {
			return versionConflictError(g.identity, g.keys[0], g.version, tool, version)
		}
		g.version = compatible
	}
	if system && g.systemKey == "" {
		g.systemKey = tool
	}
	g.keys = append(g.keys, tool)
	return nil
}

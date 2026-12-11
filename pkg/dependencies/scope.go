package dependencies

import (
	"cmp"
	"fmt"
	"maps"
	"strings"

	"github.com/Masterminds/semver/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

// declarationIdentity compares spellings without requiring native discovery for host packages.
func (t *toolIdentity) declarationIdentity(tool, version string) (id string, system bool, err error) {
	recipe, err := toolchain.SystemRecipe(t.config, tool)
	if err != nil {
		return "", false, err
	}
	target := tool
	if recipe != nil {
		target = cmp.Or(recipe.Managers["atmos"], recipe.Name)
	} else if version == toolchain.VersionSystem {
		target, err = toolchain.ResolvePathIdentity(t.config, tool)
		if err != nil {
			return "", false, err
		}
	} else if alias, ok := t.aliases[tool]; ok && !registry.IsNamedMiseLocator(tool) {
		target = alias
	}
	target = strings.TrimPrefix(strings.TrimPrefix(target, "system:"), "aqua:")
	if canonical, ok := toolchain.BuiltinAliases[target]; ok {
		target = canonical
	}
	return target, recipe != nil, nil
}

type declarationID struct {
	name string
	path bool
}

type declaration struct {
	name, version string
	system        bool
}

func compatibleVersion(a, b string) (string, error) {
	switch {
	case a == b || a == "present" || a == "latest":
		return b, nil
	case b == "present" || b == "latest":
		return a, nil
	}
	if validSemverConstraint(a) && validSemverConstraint(b) {
		if isConstraint(a) {
			return mergeToolVersion(a, b)
		}
		if isConstraint(b) {
			return mergeToolVersion(b, a)
		}
	}
	return "", fmt.Errorf("%w: incompatible versions %q and %q", errUtils.ErrDependencyConstraint, a, b)
}

// scope coalesces equivalent declarations before any package is provisioned.
func (t *toolIdentity) scope(deps map[string]string, compare bool) (map[declarationID]declaration, error) {
	result := make(map[declarationID]declaration, len(deps))
	for _, name := range sortedKeys(deps) {
		id, system, err := t.declarationIdentity(name, deps[name])
		if err != nil {
			return nil, err
		}
		id = t.scopeIdentity(id, name, deps[name], system, compare)
		d := declaration{name, deps[name], system}
		key := declarationID{name: id, path: d.version == toolchain.VersionSystem}
		if prior, ok := result[key]; ok {
			version, err := compatibleVersion(prior.version, d.version)
			if err != nil {
				return nil, fmt.Errorf("dependencies.tools[%q] and dependencies.tools[%q]: %w", prior.name, name, err)
			}
			if prior.system || !system {
				d = prior
			}
			d.version = version
		}
		result[key] = d
	}
	return result, nil
}

func (t *toolIdentity) scopeIdentity(id, name, version string, system, compare bool) string {
	if _, _, canonical := splitOwnerRepo(id); !compare || canonical || version == toolchain.VersionSystem {
		return id
	}
	if system {
		name = id
	}
	return t.installedDeclarationID(name, version, id)
}

func (t *toolIdentity) mergeScope(parent, child map[string]string) (map[string]string, error) {
	// A range can select different backends for the same mise name. Inherit
	// matching names before comparing their resulting identities with aliases.
	parent, child, err := t.inheritSameSelectors(parent, child)
	if err != nil {
		return nil, err
	}
	// Compare catalog identities only when a qualified declaration might
	// overlap a shorthand. Short host declarations work without a native catalog.
	compare := len(parent)+len(child) > 1 && (t.hasQualifiedDeclaration(parent) || t.hasQualifiedDeclaration(child))
	prior, err := t.scope(parent, compare)
	if err != nil {
		return nil, err
	}
	next, err := t.scope(child, compare)
	if err != nil {
		return nil, err
	}
	return mergeDeclarations(prior, next)
}

func mergeDeclarations(prior, next map[declarationID]declaration) (map[string]string, error) {
	for id, d := range next {
		for _, inherited := range []declarationID{id, {name: id.name, path: !id.path}} {
			if p, ok := prior[inherited]; ok {
				version, err := d.inheritVersion(p)
				if err != nil {
					return nil, err
				}
				d.version = version
			}
		}
		next[id] = d
	}
	for id := range next {
		delete(prior, declarationID{name: id.name, path: !id.path})
	}
	maps.Copy(prior, next)
	out := make(map[string]string, len(prior))
	for _, d := range prior {
		out[d.name] = d.version
	}
	return out, nil
}

func (t *toolIdentity) inheritSameSelectors(parent, child map[string]string) (map[string]string, map[string]string, error) {
	if len(parent) == 0 || len(child) == 0 {
		return parent, child, nil
	}
	parent, child = maps.Clone(parent), maps.Clone(child)
	for _, name := range sortedKeys(child) {
		version, ok := parent[name]
		if !ok {
			continue
		}
		_, system, err := t.declarationIdentity(name, version)
		if err != nil {
			return nil, nil, err
		}
		merged, err := (declaration{name: name, version: child[name]}).inheritVersion(declaration{version: version, system: system})
		if err != nil {
			return nil, nil, err
		}
		delete(parent, name)
		child[name] = merged
	}
	return parent, child, nil
}

func (t *toolIdentity) hasQualifiedDeclaration(deps map[string]string) bool {
	for tool := range deps {
		id, _, err := t.declarationIdentity(tool, deps[tool])
		if err == nil && (strings.Contains(id, "/") || strings.HasPrefix(id, "mise:")) {
			return true
		}
	}
	return false
}

// installedDeclarationID retains the declared identity when no cached catalog can resolve it.
func (t *toolIdentity) installedDeclarationID(name, version, declared string) string {
	if isConstraint(version) && validSemverConstraint(version) {
		id, _, err := t.rangeSelection(name, version, true)
		if err != nil {
			return declared
		}
		return id
	}
	owner, repo, err := t.installer().ResolveInstalledIdentity(name, version)
	if err != nil {
		return declared
	}
	return owner + "/" + repo
}

func (d declaration) inheritVersion(parent declaration) (string, error) {
	// Presence and manager-native exact revisions are concrete defaults.
	if parent.system && !validSemverConstraint(parent.version) {
		return d.version, nil
	}
	version, err := mergeToolVersion(parent.version, d.version)
	if err != nil {
		return "", fmt.Errorf("%w: tool %q child version %q must satisfy parent constraint %q: %w", errUtils.ErrDependencyConstraint, d.name, d.version, parent.version, err)
	}
	return version, nil
}

func validSemverConstraint(value string) bool {
	_, err := semver.NewConstraint(value)
	return err == nil
}

package dependencies

import (
	"fmt"
	"strings"

	"github.com/Masterminds/semver/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

// declarationIdentity compares spellings without requiring native discovery for host packages.
func (t *toolIdentity) declarationIdentity(tool string) (id string, system bool, err error) {
	recipe, err := toolchain.SystemRecipe(t.config, tool)
	if err != nil {
		return "", false, err
	}
	target := tool
	if recipe != nil {
		target = recipe.Managers["atmos"]
		if target == "" {
			target = recipe.Name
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
func (t *toolIdentity) scope(deps map[string]string, compare bool) (map[string]declaration, error) {
	result := make(map[string]declaration, len(deps))
	for _, name := range sortedKeys(deps) {
		id, system, err := t.declarationIdentity(name)
		if err != nil {
			return nil, err
		}
		id = t.scopeIdentity(id, name, deps[name], system, compare)
		d := declaration{name, deps[name], system}
		if prior, ok := result[id]; ok {
			version, err := compatibleVersion(prior.version, d.version)
			if err != nil {
				return nil, fmt.Errorf("dependencies.tools[%q] and dependencies.tools[%q]: %w", prior.name, name, err)
			}
			if prior.system || !system {
				d = prior
			}
			d.version = version
		}
		result[id] = d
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
	for id, d := range next {
		if p, ok := prior[id]; ok {
			d.version, err = d.inheritVersion(p)
			if err != nil {
				return nil, err
			}
		}
		prior[id] = d
	}
	out := make(map[string]string, len(prior))
	for _, d := range prior {
		out[d.name] = d.version
	}
	return out, nil
}

func (t *toolIdentity) hasQualifiedDeclaration(deps map[string]string) bool {
	for tool := range deps {
		id, _, err := t.declarationIdentity(tool)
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

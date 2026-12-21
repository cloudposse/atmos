package toolchain

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

// SystemRecipe identifies requirements that opt in to host provisioning. It can
// be called for ordinary CLI tools without consulting a remote catalog.
func SystemRecipe(config *schema.AtmosConfiguration, name string) (*registry.Tool, error) {
	defer perf.Track(config, "toolchain.SystemRecipe")()
	ref, err := resolveSystemReference(config, name)
	if err != nil {
		return nil, err
	}
	recipe, err := configuredSystemRecipe(config, ref.target)
	if err != nil || recipe != nil {
		return recipe, err
	}
	target, hostID, shorthand := ref.target, ref.hostID, ref.system
	if !shorthand {
		return nil, nil
	}
	id := strings.TrimPrefix(strings.TrimPrefix(target, "mise:"), "aqua:")
	hostID = strings.TrimPrefix(strings.TrimPrefix(hostID, "mise:"), "aqua:")
	bin := path.Base(hostID)
	if !systemID.MatchString(id) || !systemID.MatchString(hostID) {
		return nil, fmt.Errorf("%w: invalid system requirement %q", ErrInvalidToolSpec, name)
	}
	return &registry.Tool{Name: bin, Type: "system", Managers: map[string]string{"apt": bin, "apk": bin, "brew": bin, "nix": "nixpkgs#" + bin, "atmos": target}}, nil
}

type systemReference struct {
	target, hostID string
	system         bool
}

func resolveSystemReference(config *schema.AtmosConfiguration, name string) (systemReference, error) {
	target, system := strings.CutPrefix(name, "system:")
	ref := systemReference{target: target, hostID: target, system: system}
	if config == nil {
		return ref, nil
	}
	var seen []string
	for {
		alias, ok := config.Toolchain.Aliases[ref.target]
		if !ok || registry.IsNamedMiseLocator(ref.target) {
			return ref, nil
		}
		if slices.Contains(seen, ref.target) {
			return ref, fmt.Errorf("%w: circular alias: %s", ErrInvalidToolSpec, strings.Join(append(seen, ref.target), " -> "))
		}
		seen = append(seen, ref.target)
		ref.target = alias
		if inner, ok := strings.CutPrefix(alias, "system:"); ok {
			ref.target, ref.hostID, ref.system = inner, inner, true
		}
	}
}

func configuredSystemRecipe(config *schema.AtmosConfiguration, target string) (*registry.Tool, error) {
	if config == nil || registry.IsNamedMiseLocator(target) {
		return nil, nil
	}
	winner := systemRecipeRegistry(config, target)
	if winner == nil {
		return nil, nil
	}
	configured, err := registry.LoadNamedFromConfig(config, winner.Name)
	if err != nil {
		return nil, err
	}
	owner, repo, _ := strings.Cut(target, "/")
	recipe, err := configured.GetTool(owner, repo)
	if err != nil {
		return nil, err
	}
	if recipe.Type != "system" {
		return nil, nil
	}
	recipe.Registry = winner.Name
	return recipe, nil
}

func systemRecipeRegistry(config *schema.AtmosConfiguration, target string) *schema.ToolchainRegistry {
	var winner *schema.ToolchainRegistry
	for i := range config.Toolchain.Registries {
		entry := &config.Toolchain.Registries[i]
		if entry.Type == managerAtmos && entry.Tools[target] != nil && (winner == nil || entry.Priority > winner.Priority) {
			winner = entry
		}
	}
	return winner
}

// systemRecipeID distinguishes configured recipes even when they expose the same
// executable. An inferred recipe is defined by its host package and native fallback.
func systemRecipeID(recipe *registry.Tool) string {
	if recipe.RepoOwner != "" {
		return recipe.RepoOwner + "/" + recipe.RepoName
	}
	return "system:" + recipe.Name + "=" + recipe.Managers[managerAtmos]
}

// systemManifestKeys returns existing spellings of the same system requirement.
func systemManifestKeys(cfg *schema.AtmosConfiguration, manifest *ToolVersions, id string) []string {
	var keys []string
	for name := range manifest.Tools {
		recipe, err := SystemRecipe(cfg, name)
		// An invalid, unrelated declaration cannot identify the requested recipe.
		if err == nil && recipe != nil && systemRecipeID(recipe) == id {
			keys = append(keys, name)
		}
	}
	slices.Sort(keys)
	return keys
}

var systemID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(/[A-Za-z0-9][A-Za-z0-9._+-]*)?$`)

var systemPin = regexp.MustCompile(`^v?[0-9][0-9A-Za-z.+:~_-]*$`)

func validateSystemPin(v string) error {
	if v != "present" && !systemPin.MatchString(v) {
		return fmt.Errorf("%w: expected present or an exact package version, got %q", ErrInvalidToolSpec, v)
	}
	return nil
}

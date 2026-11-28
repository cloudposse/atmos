package adoption

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
	stackadoption "github.com/cloudposse/atmos/pkg/stack/adoption"
	stackimports "github.com/cloudposse/atmos/pkg/stack/imports"
	"github.com/cloudposse/atmos/pkg/terraform/backend"
)

func (r *request) registrationWorkspace(ctx context.Context, engine Engine, entry deployment, relative string) (string, error) {
	openTofu, err := usesTofu(ctx, r.Dir, engine)
	if err != nil {
		return "", err
	}
	env := componentDataDir{}.overlay(entry.Fields)
	dataDir, err := effectiveDataDir(r.Dir, r.Config, cmp.Or(env.override, env.env))
	if err != nil {
		return "", err
	}
	layout, err := backend.ResolveLocalStateWithOptions(r.Dir, openTofu, backend.LocalStateOptions{DataDir: dataDir})
	if err != nil {
		return "", err
	}
	workspace, err := verifiedWorkspace(dataDir, layout, cmp.Or(r.Workspace, entry.Metadata.Workspace))
	if err != nil || r.ShareState || entry.Metadata.Component == relative {
		return workspace, err
	}
	return r.checkStateTarget(layout, workspace)
}

func (r *request) checkStateTarget(layout backend.LocalState, workspace string) (string, error) {
	owners, err := r.registeredStateTargets()
	if err != nil {
		return "", err
	}
	for {
		state, err := filesystem.CanonicalPath(layout.Path(workspace))
		if err != nil {
			return "", err
		}
		owner, exists := owners[state]
		if !exists {
			return workspace, nil
		}
		workspace, err = r.chooseStateTarget(layout, workspace, owner)
		if err != nil || r.ShareState {
			return workspace, err
		}
	}
}

var promptStateTarget = flags.PromptForValue

func (r *request) chooseStateTarget(layout backend.LocalState, current, owner string) (string, error) {
	const share = "Share this state with the existing instance"
	message := fmt.Sprintf("Workspace %q uses the same local state as %s", current, owner)
	if !r.Interactive {
		return "", fmt.Errorf("%w: %s; choose another existing --workspace or pass --share-state to share it intentionally", errUtils.ErrInvalidStackConfig, message)
	}
	names := []string{"default"}
	entries, err := os.ReadDir(layout.Workspaces)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != "default" {
			names = append(names, e.Name())
		}
	}
	names = slices.DeleteFunc(names, func(name string) bool { return name == current || r.atlantisWorkspace != "" })
	selected, err := promptStateTarget("workspace", message+". Choose a target or press Esc to cancel.", append(names, share))
	if err == nil && selected == share {
		r.ShareState = true
		return current, nil
	}
	return selected, err
}

func (r *request) registeredStateTargets() (map[string]string, error) {
	base, stacks, err := r.layout()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(stacks)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	owners := make(map[string]string)
	for _, f := range entries {
		if f.IsDir() || filepath.Ext(f.Name()) != ".yaml" {
			continue
		}
		if err := indexManifestStates(filepath.Join(stacks, f.Name()), base, r.Config, owners); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
	}
	return owners, nil
}

func indexManifestStates(file, base string, config *schema.AtmosConfiguration, owners map[string]string) error {
	// A unit import contributes one named Terragrunt component. Its local command,
	// tool pins and environment are overrides for that unit, not a native root.
	inventory := stateInventory{
		stacks:        filepath.Dir(file),
		units:         make(map[string]bool),
		entries:       make(map[string]deployment),
		visiting:      make(map[string]bool),
		componentDirs: make(map[string]componentDataDir),
	}
	stack, err := inventory.load(file)
	if err != nil {
		return err
	}
	if len(inventory.entries) > 0 && inventory.workspaceOverride != "" {
		return fmt.Errorf("%w: cannot establish native state with a workspace template or pattern in %s", errUtils.ErrInvalidStackConfig, inventory.workspaceOverride)
	}
	stack = cmp.Or(stack, strings.TrimSuffix(filepath.Base(file), ".yaml"))
	for _, name := range slices.Sorted(maps.Keys(inventory.entries)) {
		entry := inventory.entries[name]
		label := fmt.Sprintf("component %s in Atmos stack %s (workspace %s)", name, stack, entry.Metadata.Workspace)
		dir := filepath.Join(base, filepath.FromSlash(entry.Metadata.Component))
		setting := inventory.dataDir(name)
		dataDir, err := effectiveDataDir(dir, config, setting)
		if err != nil {
			return fmt.Errorf("inspect environment for %s: %w", label, err)
		}
		if err := indexDeployment(dir, dataDir, entry, label, owners); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
	}
	return nil
}

type stateInventory struct {
	stacks                   string
	units                    map[string]bool
	entries                  map[string]deployment
	visiting                 map[string]bool
	workspaceOverride        string
	globalDir, terraformDir  dataDirSetting
	componentDirs            map[string]componentDataDir
	hasOverrides, hasImports bool
	overrideDir              dataDirSetting
}

func (i *stateInventory) load(file string) (string, error) {
	if i.visiting[file] {
		return "", fmt.Errorf("%w: cyclic import of %s", errUtils.ErrInvalidStackConfig, file)
	}
	i.visiting[file] = true
	defer delete(i.visiting, file)
	data, _, err := stackadoption.ReadRegular(file)
	if err != nil {
		return "", err
	}
	var manifest adoptionManifest
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("%s: %w", file, err)
	}
	for _, item := range manifest.Import {
		if err := i.loadImport(file, item); err != nil {
			return "", err
		}
	}
	return manifest.Name, i.collectEntries(file, &manifest)
}

func (i *stateInventory) collectEntries(file string, manifest *adoptionManifest) error {
	i.collectDataDirs(manifest)
	var metadata map[string]any
	node := manifest.Shared["metadata"]
	if err := node.Decode(&metadata); err != nil {
		return err
	}
	if overridesStateWorkspace(metadata) {
		i.workspaceOverride = file
	}
	inherited := len(i.visiting) > 1 || len(manifest.Import) > 0 || len(manifest.Shared) > 0
	return i.addEntries(file, manifest, inherited)
}

func (i *stateInventory) addEntries(file string, manifest *adoptionManifest, inherited bool) error {
	for _, name := range slices.Sorted(maps.Keys(manifest.Components.Terraform)) {
		entry := manifest.Components.Terraform[name]
		i.componentDirs[name] = i.componentDirs[name].overlay(entry.Fields)
		implicit := entry.Metadata.Component == "" && entry.Metadata.Workspace == "" && entry.Metadata.Other["inherits"] == nil
		if implicit && (i.units[name] || !inherited) {
			continue
		}
		if i.units[name] || !literalTarget(entry) {
			return fmt.Errorf("%w: cannot establish native state for component %s in %s", errUtils.ErrInvalidStackConfig, name, file)
		}
		i.entries[name] = entry
	}
	return nil
}

// A workspace pattern or template takes precedence over terraform_workspace.
func overridesStateWorkspace(metadata map[string]any) bool {
	return metadata["terraform_workspace_template"] != nil || metadata["terraform_workspace_pattern"] != nil
}

func literalTarget(entry deployment) bool {
	return !overridesStateWorkspace(entry.Metadata.Other) && entry.Metadata.Other["inherits"] == nil &&
		entry.Metadata.Component != "" && entry.Metadata.Workspace != "" &&
		!stackimports.IsTemplatedPath(entry.Metadata.Component) && !stackimports.IsTemplatedPath(entry.Metadata.Workspace)
}

func (i *stateInventory) loadImport(file string, raw any) error {
	path := stateImportPath(raw)
	if path == "" || stackimports.IsTemplatedPath(path) {
		return fmt.Errorf("%w: cannot establish state owners from dynamic import in %s", errUtils.ErrInvalidStackConfig, file)
	}
	if unit, ok := strings.CutPrefix(path, unitScheme); ok && filepath.Base(unit) == unitFile && !strings.ContainsAny(unit, `\?#*[{`) {
		name := unitName(unit)
		if _, native := i.entries[name]; native {
			return fmt.Errorf("%w: %s also imports Terragrunt component %s", errUtils.ErrInvalidStackConfig, file, name)
		}
		i.units[name] = true
		return nil
	}
	if stackimports.IsRemote(path) {
		return fmt.Errorf("%w: cannot establish state owners from import %s in %s", errUtils.ErrInvalidStackConfig, path, file)
	}
	return i.loadLocalImport(path, file)
}

// Object imports with conditions or rendering context need the full stack processor.
func stateImportPath(raw any) string {
	if obj, ok := raw.(map[string]any); ok && len(obj) == 1 {
		raw = obj["path"]
	}
	path, _ := raw.(string)
	return path
}

func (i *stateInventory) loadLocalImport(path, file string) error {
	files, err := stackimports.ResolveLocal(path, file, i.stacks)
	if err != nil {
		return err
	}
	for _, match := range files {
		if stackimports.IsTemplateFile(match) {
			return fmt.Errorf("%w: cannot establish state owners from template %s", errUtils.ErrInvalidStackConfig, match)
		}
		if _, err := i.load(match); err != nil {
			return err
		}
	}
	return nil
}

// A wrapper can launch either engine. Consider both native file layouts without
// executing another component's wrapper during discovery.
func indexDeployment(dir, dataDir string, entry deployment, owner string, owners map[string]string) error {
	engines := []bool{false, true}
	switch strings.TrimSuffix(filepath.Base(entry.Command), ".exe") {
	case terraform:
		engines = []bool{false}
	case tofu:
		engines = []bool{true}
	}
	for _, openTofu := range engines {
		layout, err := backend.ResolveLocalStateWithOptions(dir, openTofu, backend.LocalStateOptions{DataDir: dataDir, UseCachedPaths: true})
		if errors.Is(err, backend.ErrNonLocalBackend) {
			continue
		}
		if err != nil {
			return err
		}
		key, err := filesystem.CanonicalPath(layout.Path(entry.Metadata.Workspace))
		if err != nil {
			return err
		}
		owners[key] = owner
	}
	return nil
}

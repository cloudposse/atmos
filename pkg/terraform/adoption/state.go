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
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/naming"
	"github.com/cloudposse/atmos/pkg/schema"
	stackadoption "github.com/cloudposse/atmos/pkg/stack/adoption"
	stackimports "github.com/cloudposse/atmos/pkg/stack/imports"
	"github.com/cloudposse/atmos/pkg/terraform/backend"
	"github.com/cloudposse/atmos/pkg/terraform/clean"
)

func (r *request) registrationWorkspace(ctx context.Context, engine Engine, entry deployment, relative string) (string, error) {
	openTofu, err := usesTofu(ctx, r.Dir, engine)
	if err != nil {
		return "", err
	}
	env := componentEnv{}.overlay(clean.EnvTFDataDir, entry.Fields)
	dataDir, err := effectiveDataDir(r.Dir, r.Config, cmp.Or(env.override, env.env))
	if err != nil {
		return "", err
	}
	layout, err := backend.ResolveLocalStateWithOptions(r.Dir, openTofu, backend.LocalStateOptions{DataDir: dataDir})
	if err != nil {
		return "", err
	}
	selected, err := r.requestedWorkspace(entry)
	if err != nil {
		return "", err
	}
	workspace, err := verifiedWorkspace(dataDir, layout, selected)
	if err != nil {
		return "", err
	}
	if workspace != cfg.TerraformDefaultWorkspace && !localWorkspacesEnabled(r.Config) {
		return "", fmt.Errorf("%w: workspace %q cannot be adopted when components.terraform.workspaces_enabled is false", errUtils.ErrInvalidStackConfig, workspace)
	}
	workspace, err = r.checkStateTarget(layout, workspace, entry.Metadata.Component == relative)
	if err != nil {
		return "", err
	}
	state, err := filesystem.CanonicalPath(layout.Path(workspace))
	if err != nil {
		return "", err
	}
	return workspace, r.ReviewStateTarget(state)
}

// Adoption resolves only local backends; runtime naming owns the workspace policy.
func localWorkspacesEnabled(config *schema.AtmosConfiguration) bool {
	return config == nil || naming.WorkspacesEnabled(config, &schema.ConfigAndStacksInfo{})
}

func (r *request) checkStateTarget(layout backend.LocalState, workspace string, sameComponent bool) (string, error) {
	if r.ShareState || sameComponent {
		return workspace, nil
	}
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
		workspace, err = r.chooseStateTarget(layout, workspace, owner, state)
		if err != nil || r.ShareState {
			return workspace, err
		}
	}
}

var promptStateTarget = flags.PromptForValue

func (r *request) chooseStateTarget(layout backend.LocalState, current, owner, state string) (string, error) {
	const share = "Share this state with the existing instance"
	message := fmt.Sprintf("Workspace %q uses the same local state as %s at %s", current, owner, state)
	if !r.Interactive {
		return "", fmt.Errorf("%w: %s; choose another existing --workspace or pass --share-state to share it intentionally", errUtils.ErrInvalidStackConfig, message)
	}
	names, err := r.alternativeWorkspaces(layout, current)
	if err != nil {
		return "", err
	}
	selected, err := promptStateTarget("workspace", message+". Choose a target or press Esc to cancel.", append(names, share))
	if err == nil && selected == share {
		r.ShareState = true
		return current, nil
	}
	if err != nil {
		return "", err
	}
	return verifiedWorkspace("", layout, selected)
}

// Atlantis fixes the workspace in its own project configuration.
func (r *request) alternativeWorkspaces(layout backend.LocalState, current string) ([]string, error) {
	if r.atlantisWorkspace != "" || !localWorkspacesEnabled(r.Config) {
		return nil, nil
	}
	names := []string{cfg.TerraformDefaultWorkspace}
	entries, err := os.ReadDir(layout.Workspaces)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != cfg.TerraformDefaultWorkspace {
			names = append(names, entry.Name())
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return name == current }), nil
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
		stacks:     filepath.Dir(file),
		units:      make(map[string]bool),
		entries:    make(map[string]deployment),
		visiting:   make(map[string]bool),
		files:      make(map[string]*stateManifest),
		dataDirs:   newStateEnvInventory(clean.EnvTFDataDir),
		workspaces: newStateEnvInventory(workspaceEnv),
	}
	if err := inventory.load(file); err != nil {
		return err
	}
	if inventory.repeated {
		if err := inventory.reapply(file); err != nil {
			return err
		}
	}
	stack, err := inventory.files[file].manifest.literalStackName(config)
	if err != nil {
		return err
	}
	if len(inventory.entries) > 0 && inventory.workspaceOverride != "" {
		return fmt.Errorf("%w: cannot establish native state with a workspace template or pattern in %s", errUtils.ErrInvalidStackConfig, inventory.workspaceOverride)
	}
	stack = cmp.Or(stack, strings.TrimSuffix(filepath.Base(file), ".yaml"))
	return inventory.indexOwners(stack, base, config, owners)
}

func (inventory *stateInventory) indexOwners(stack, base string, config *schema.AtmosConfiguration, owners map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(inventory.entries)) {
		entry := inventory.entries[name]
		if entry.Metadata.Workspace == "" {
			// Standalone components without a base use the stack name as their workspace.
			entry.Metadata.Workspace = strings.ReplaceAll(stack, "/", "-")
		}
		if !localWorkspacesEnabled(config) {
			entry.Metadata.Workspace = cfg.TerraformDefaultWorkspace
		}
		dir := filepath.Join(base, filepath.FromSlash(entry.Metadata.Component))
		dataDir, err := effectiveDataDir(dir, config, inventory.dataDirs.effective(name))
		if err != nil {
			return fmt.Errorf("inspect environment for component %s in Atmos stack %s: %w", name, stack, err)
		}
		workspaces, err := ownerWorkspaces(config, inventory.workspaces.effective(name), entry.Metadata.Workspace)
		if err != nil {
			return fmt.Errorf("inspect workspace for component %s in Atmos stack %s: %w", name, stack, err)
		}
		owner := fmt.Sprintf("component %s in Atmos stack %s", name, stack)
		if err := entry.indexStateTargets(dir, dataDir, owner, workspaces, owners); err != nil {
			return fmt.Errorf("%s: %w", owner, err)
		}
	}
	return nil
}

// stateManifest records only literal, locally resolved import edges.
type stateManifest struct {
	manifest *adoptionManifest
	imports  []string
}

type stateInventory struct {
	files                map[string]*stateManifest
	repeated             bool
	stacks               string
	units                map[string]bool
	entries              map[string]deployment
	visiting             map[string]bool
	workspaceOverride    string
	dataDirs, workspaces stateEnvInventory
}

func (i *stateInventory) load(file string) error {
	if i.visiting[file] {
		return fmt.Errorf("%w: cyclic import of %s", errUtils.ErrInvalidStackConfig, file)
	}
	if i.files[file] != nil {
		i.repeated = true
		return nil
	}
	i.visiting[file] = true
	defer delete(i.visiting, file)
	data, _, err := stackadoption.ReadRegular(file)
	if err != nil {
		return err
	}
	var manifest adoptionManifest
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	i.files[file] = &stateManifest{manifest: &manifest}
	for _, item := range manifest.Import {
		if err := i.loadImport(file, item); err != nil {
			return err
		}
	}
	return i.collectEntries(file, &manifest, len(i.visiting) > 1)
}

// The first traversal validates ordered unit/native ownership and cycles. A shared
// file may appear again after a sibling overrides it. For the flattened state fields,
// only the last occurrence of each assignment matters. Walk in reverse import order
// to find those occurrences in linear time, then apply them from lowest precedence.
func (i *stateInventory) reapply(root string) error {
	var reverse []string
	seen := make(map[string]bool)
	var visit func(string)
	visit = func(file string) {
		if seen[file] {
			return
		}
		seen[file] = true
		reverse = append(reverse, file)
		for _, child := range slices.Backward(i.files[file].imports) {
			visit(child)
		}
	}
	visit(root)
	for _, file := range slices.Backward(reverse) {
		if err := i.collectEntries(file, i.files[file].manifest, file != root); err != nil {
			return err
		}
	}
	return nil
}

func (i *stateInventory) collectEntries(file string, manifest *adoptionManifest, imported bool) error {
	i.dataDirs.collect(manifest)
	i.workspaces.collect(manifest)
	var metadata map[string]any
	node := manifest.Shared["metadata"]
	if err := node.Decode(&metadata); err != nil {
		return err
	}
	if overridesStateWorkspace(metadata) {
		i.workspaceOverride = file
	}
	inherited := imported || len(manifest.Import) > 0 || len(manifest.Shared) > 0
	return i.addEntries(file, manifest, inherited)
}

func (i *stateInventory) addEntries(file string, manifest *adoptionManifest, inherited bool) error {
	for _, name := range slices.Sorted(maps.Keys(manifest.Components.Terraform)) {
		entry := manifest.Components.Terraform[name]
		i.dataDirs.overlay(name, entry.Fields)
		i.workspaces.overlay(name, entry.Fields)
		if !inherited && entry.Metadata.Other["type"] == "abstract" {
			continue
		}
		if entry.hasImplicitTarget() && i.units[name] {
			continue
		}
		// Standalone literal components use the filename and workspace defaults.
		if !inherited && entry.hasLiteralDefaults(name) {
			entry.Metadata.Component = name
		} else if i.units[name] || !literalTarget(entry) {
			return fmt.Errorf("%w: cannot establish native state for component %s in %s", errUtils.ErrInvalidStackConfig, name, file)
		}
		i.entries[name] = entry
	}
	return nil
}

func (entry *deployment) hasImplicitTarget() bool {
	return entry.Metadata.Component == "" && entry.Metadata.Workspace == "" && entry.Metadata.Other["inherits"] == nil
}

// A legacy base or computed name needs the full stack processor.
func (entry *deployment) hasLiteralDefaults(name string) bool {
	_, legacyBase := entry.Fields["component"]
	return entry.hasImplicitTarget() && !legacyBase && filepath.IsLocal(name) && !overridesStateWorkspace(entry.Metadata.Other) && !stackimports.IsTemplatedPath(name)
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
		i.files[file].imports = append(i.files[file].imports, match)
		if err := i.load(match); err != nil {
			return err
		}
	}
	return nil
}

// A wrapper can launch either engine. Consider both native file layouts without
// executing another component's wrapper during discovery.
func (entry *deployment) indexStateTargets(dir, dataDir, owner string, workspaces []string, owners map[string]string) error {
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
		for _, workspace := range workspaces {
			key, err := filesystem.CanonicalPath(layout.Path(workspace))
			if err != nil {
				return err
			}
			owners[key] = fmt.Sprintf("%s (workspace %s)", owner, workspace)
		}
	}
	return nil
}

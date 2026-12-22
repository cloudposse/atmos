package adoption

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	"github.com/cloudposse/atmos/pkg/terraform/autoinit"
	"github.com/cloudposse/atmos/pkg/terraform/clean"
)

const (
	unknownEnv   = "unknown"
	workspaceEnv = "TF_WORKSPACE"
)

// Keep state-related environment settings unevaluated while merging stack imports.
type envSetting struct {
	value string
	tag   string
}

func readEnv(variable string, fields map[string]yaml.Node, sections ...string) envSetting {
	for _, key := range sections {
		node, ok := fields[key]
		if !ok {
			return envSetting{}
		}
		if node.Tag == "!unset" {
			return envSetting{tag: "!unset"}
		}
		if node.ShortTag() != "!!map" {
			return envSetting{tag: unknownEnv}
		}
		fields = nil
		if err := node.Decode(&fields); err != nil {
			return envSetting{tag: unknownEnv}
		}
	}
	key, uncertain := envKey(fields, runtime.GOOS, variable)
	if uncertain {
		return envSetting{tag: unknownEnv}
	}
	node, exists := fields[key]
	if !exists {
		return envSetting{}
	}
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	return envSetting{value: node.Value, tag: node.ShortTag()}
}

// Windows subprocesses match environment keys without regard to case.
func envKey[V any](fields map[string]V, goos, variable string) (string, bool) {
	if goos != "windows" {
		return variable, false
	}
	var key string
	for k := range fields {
		if !strings.EqualFold(k, variable) {
			continue
		}
		if key != "" {
			return "", true
		}
		key = k
	}
	return cmp.Or(key, variable), false
}

// Component overrides win over component env, including when both layers are
// assembled across several imports.
type componentEnv struct {
	env, override envSetting
}

func (d componentEnv) overlay(variable string, fields map[string]yaml.Node) componentEnv {
	// The deprecated component attribute can inherit an environment from an arbitrary base.
	if _, inherits := fields["component"]; inherits {
		d.env = envSetting{tag: unknownEnv}
	}
	return componentEnv{
		env:      cmp.Or(readEnv(variable, fields, cfg.EnvSectionName), d.env),
		override: cmp.Or(readEnv(variable, fields, cfg.OverridesSectionName, cfg.EnvSectionName), d.override),
	}
}

type stateEnvInventory struct {
	variable                    string
	global, terraform, override envSetting
	components                  map[string]componentEnv
	hasOverrides, hasImports    bool
}

func newStateEnvInventory(variable string) stateEnvInventory {
	return stateEnvInventory{variable: variable, components: make(map[string]componentEnv)}
}

func (i *stateEnvInventory) overlay(name string, fields map[string]yaml.Node) {
	i.components[name] = i.components[name].overlay(i.variable, fields)
}

func (i *stateEnvInventory) collect(manifest *adoptionManifest) {
	i.global = cmp.Or(readEnv(i.variable, manifest.Shared, cfg.EnvSectionName), i.global)
	i.terraform = cmp.Or(readEnv(i.variable, manifest.Shared, terraform, cfg.EnvSectionName), i.terraform)
	i.hasImports = i.hasImports || len(manifest.Import) > 0
	global := manifest.Shared[cfg.OverridesSectionName]
	var section struct{ Overrides yaml.Node }
	node := manifest.Shared[terraform]
	if err := node.Decode(&section); err != nil {
		i.override = envSetting{tag: unknownEnv}
		i.hasOverrides = true
		return
	}
	i.override = cmp.Or(readEnv(i.variable, manifest.Shared, terraform, cfg.OverridesSectionName, cfg.EnvSectionName), readEnv(i.variable, manifest.Shared, cfg.OverridesSectionName, cfg.EnvSectionName), i.override)
	i.hasOverrides = i.hasOverrides || len(global.Content) > 0 || len(section.Overrides.Content) > 0 || i.override.tag != ""
}

func (i *stateEnvInventory) effective(name string) envSetting {
	component := i.components[name]
	// Import-scope overrides are copied onto components while walking the import
	// graph. A flattened inventory cannot attribute a sibling's overrides.
	if i.hasOverrides && i.hasImports && (i.override.tag != "" || component.override.tag != "") {
		return envSetting{tag: unknownEnv}
	}
	return cmp.Or(i.override, component.override, component.env, i.terraform, i.global)
}

func effectiveDataDir(dir string, config *schema.AtmosConfiguration, setting envSetting) (string, error) {
	setting, err := literalStateEnv(clean.EnvTFDataDir, config, setting)
	if err != nil {
		return "", err
	}
	return autoinit.DataDir(dir, func(string) (string, bool) { return setting.value, setting.tag == "!!str" }), nil
}

func (r *request) requestedWorkspace(entry deployment) (string, error) {
	env := componentEnv{}.overlay(workspaceEnv, entry.Fields)
	selected, err := effectiveWorkspace(r.Config, cmp.Or(env.override, env.env), cmp.Or(r.Workspace, entry.Metadata.Workspace))
	if err == nil && r.Workspace != "" && r.Workspace != selected {
		return "", fmt.Errorf("%w: requested workspace %q conflicts with TF_WORKSPACE %q", errUtils.ErrInvalidStackConfig, r.Workspace, selected)
	}
	return selected, err
}

func effectiveWorkspace(config *schema.AtmosConfiguration, setting envSetting, fallback string) (string, error) {
	setting, err := literalStateEnv(workspaceEnv, config, setting)
	if err != nil {
		return "", err
	}
	return validatedWorkspace(setting.value, fallback)
}

// An existing owner runs with the process environment unless the manifest or
// project sets TF_WORKSPACE, including an explicitly empty override.
func ownerWorkspaces(config *schema.AtmosConfiguration, setting envSetting, recorded string) ([]string, error) {
	setting, err := literalStateEnv(workspaceEnv, config, setting)
	if err != nil {
		return nil, err
	}
	inherited := setting.tag == ""
	if inherited {
		//nolint:forbidigo // Match the environment inherited by the native Terraform process.
		setting.value = os.Getenv(workspaceEnv)
	}
	effective, err := validatedWorkspace(setting.value, recorded)
	if err != nil {
		return nil, err
	}
	// An inherited override is temporary. Clearing it restores the recorded target.
	if inherited && effective != recorded {
		return []string{recorded, effective}, nil
	}
	return []string{effective}, nil
}

func validatedWorkspace(value, fallback string) (string, error) {
	if value != "" && (!filepath.IsLocal(value) || value == "." || filepath.Base(value) != value) {
		return "", fmt.Errorf("%w: invalid workspace %q", errUtils.ErrInvalidStackConfig, value)
	}
	return cmp.Or(value, fallback), nil
}

func literalStateEnv(variable string, config *schema.AtmosConfiguration, setting envSetting) (envSetting, error) {
	var configured []string
	if config != nil {
		configured = config.Templates.Settings.Delimiters
	}
	delims, err := delimiters.Parse(configured)
	if err != nil {
		return envSetting{}, err
	}
	if setting.tag == "!unset" || setting.tag == "" {
		setting = configuredEnv(variable, config)
	}
	if (setting.tag != "" && setting.tag != "!!str") || delims.Contains(setting.value) || strings.HasPrefix(strings.TrimSpace(setting.value), "!") {
		return envSetting{}, fmt.Errorf("%w: cannot determine the effective %s", errUtils.ErrInvalidStackConfig, variable)
	}
	return setting, nil
}

func configuredEnv(variable string, config *schema.AtmosConfiguration) envSetting {
	if config == nil {
		return envSetting{}
	}
	key, uncertain := envKey(config.Env, runtime.GOOS, variable)
	if uncertain {
		return envSetting{tag: unknownEnv}
	}
	if value, ok := config.Env[key]; ok {
		return envSetting{value: value, tag: "!!str"}
	}
	return envSetting{}
}

package adoption

import (
	"cmp"
	"fmt"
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

const unknownDataDir = "unknown"

// Keep this one environment setting unevaluated. An empty literal clears an
// ambient TF_DATA_DIR; a higher-priority literal can also replace a dynamic value.
type dataDirSetting struct {
	value string
	tag   string
}

func readDataDir(fields map[string]yaml.Node, sections ...string) dataDirSetting {
	for _, key := range sections {
		node, ok := fields[key]
		if !ok {
			return dataDirSetting{}
		}
		if node.Tag == "!unset" {
			return dataDirSetting{tag: "!unset"}
		}
		if node.ShortTag() != "!!map" {
			return dataDirSetting{tag: unknownDataDir}
		}
		fields = nil
		if err := node.Decode(&fields); err != nil {
			return dataDirSetting{tag: unknownDataDir}
		}
	}
	key, uncertain := dataDirKey(fields, runtime.GOOS)
	if uncertain {
		return dataDirSetting{tag: unknownDataDir}
	}
	node, exists := fields[key]
	if !exists {
		return dataDirSetting{}
	}
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	return dataDirSetting{value: node.Value, tag: node.ShortTag()}
}

// Windows subprocesses match environment keys without regard to case.
func dataDirKey[V any](fields map[string]V, goos string) (string, bool) {
	if goos != "windows" {
		return clean.EnvTFDataDir, false
	}
	var key string
	for k := range fields {
		if !strings.EqualFold(k, clean.EnvTFDataDir) {
			continue
		}
		if key != "" {
			return "", true
		}
		key = k
	}
	return cmp.Or(key, clean.EnvTFDataDir), false
}

// Component overrides win over component env, including when both layers are
// assembled across several imports.
type componentDataDir struct {
	env, override dataDirSetting
}

func (d componentDataDir) overlay(fields map[string]yaml.Node) componentDataDir {
	// The deprecated component attribute can inherit an environment from an arbitrary base.
	if _, inherits := fields["component"]; inherits {
		d.env = dataDirSetting{tag: unknownDataDir}
	}
	return componentDataDir{
		env:      cmp.Or(readDataDir(fields, cfg.EnvSectionName), d.env),
		override: cmp.Or(readDataDir(fields, cfg.OverridesSectionName, cfg.EnvSectionName), d.override),
	}
}

func (i *stateInventory) collectDataDirs(manifest *adoptionManifest) {
	i.globalDir = cmp.Or(readDataDir(manifest.Shared, cfg.EnvSectionName), i.globalDir)
	i.terraformDir = cmp.Or(readDataDir(manifest.Shared, terraform, cfg.EnvSectionName), i.terraformDir)
	i.hasImports = i.hasImports || len(manifest.Import) > 0
	global := manifest.Shared[cfg.OverridesSectionName]
	var section struct{ Overrides yaml.Node }
	node := manifest.Shared[terraform]
	if err := node.Decode(&section); err != nil {
		i.overrideDir = dataDirSetting{tag: unknownDataDir}
		i.hasOverrides = true
		return
	}
	i.overrideDir = cmp.Or(readDataDir(manifest.Shared, terraform, cfg.OverridesSectionName, cfg.EnvSectionName), readDataDir(manifest.Shared, cfg.OverridesSectionName, cfg.EnvSectionName), i.overrideDir)
	i.hasOverrides = i.hasOverrides || len(global.Content) > 0 || len(section.Overrides.Content) > 0 || i.overrideDir.tag != ""
}

func (i *stateInventory) dataDir(name string) dataDirSetting {
	component := i.componentDirs[name]
	if i.hasOverrides {
		// Import-scope overrides are copied onto components while walking the import
		// graph. A flattened inventory cannot attribute a sibling's overrides.
		if i.hasImports && (i.overrideDir.tag != "" || component.override.tag != "") {
			return dataDirSetting{tag: unknownDataDir}
		}
		component.override = i.overrideDir
	}
	return cmp.Or(component.override, component.env, i.terraformDir, i.globalDir)
}

func effectiveDataDir(dir string, config *schema.AtmosConfiguration, setting dataDirSetting) (string, error) {
	var configured []string
	if config != nil {
		configured = config.Templates.Settings.Delimiters
	}
	delims, err := delimiters.Parse(configured)
	if err != nil {
		return "", err
	}
	if setting.tag == "!unset" || setting.tag == "" {
		setting = configuredDataDir(config)
	}
	if (setting.tag != "" && setting.tag != "!!str") || delims.Contains(setting.value) || strings.HasPrefix(strings.TrimSpace(setting.value), "!") {
		return "", fmt.Errorf("%w: cannot determine the effective TF_DATA_DIR for %s", errUtils.ErrInvalidStackConfig, dir)
	}
	return autoinit.DataDir(dir, func(string) (string, bool) { return setting.value, setting.tag == "!!str" }), nil
}

func configuredDataDir(config *schema.AtmosConfiguration) dataDirSetting {
	if config == nil {
		return dataDirSetting{}
	}
	key, uncertain := dataDirKey(config.Env, runtime.GOOS)
	if uncertain {
		return dataDirSetting{tag: unknownDataDir}
	}
	if value, ok := config.Env[key]; ok {
		return dataDirSetting{value: value, tag: "!!str"}
	}
	return dataDirSetting{}
}

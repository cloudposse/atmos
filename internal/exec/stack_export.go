package exec

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	componentcfg "github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
)

// ExportStack selects an authored declaration before the processor adds runtime
// metadata. A single entry and its stack.export method use the same document.
func ExportStack(ctx context.Context, config *schema.AtmosConfiguration, name, format string) ([]byte, error) {
	defer perf.Track(config, "exec.ExportStack")()
	opts := &StackLoadOptions{Context: ctx, StaticOnly: true, SkipTemplates: true}
	inputs, err := expandManifestInputs(config.StackConfigFilesAbsolutePaths, true, false, opts)
	if err != nil {
		return nil, err
	}
	if _, err = manifestKeys(inputs, config.StacksBaseAbsolutePath); err != nil {
		return nil, err
	}
	var selected *manifest.Document
	for _, input := range inputs {
		if strings.HasSuffix(input.path, manifest.StarExtension) && input.document.Name == name {
			selected = input.document
			break
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("%w: no Starlark declaration for stack %q", errUtils.ErrInvalidStackManifest, name)
	}
	parents, err := exportParents(config, inputs, name, opts)
	if err != nil {
		return nil, err
	}
	if len(parents) == 1 {
		return manifest.Export(*selected, format)
	}
	doc, err := composeExport(config, name, parents)
	if err != nil {
		return nil, err
	}
	return manifest.Export(doc, format)
}

func exportParents(config *schema.AtmosConfiguration, inputs []stackManifestInput, name string, opts *StackLoadOptions) (map[string]map[string]any, error) {
	parents := map[string]map[string]any{}
	for _, input := range inputs {
		matches, err := exportParentMatches(config, input, name)
		if err != nil {
			return nil, err
		}
		if !matches {
			continue
		}
		result, err := processManifestWithOptions(config, config.StacksBaseAbsolutePath, input.path, input.options(opts), "")
		if err != nil {
			return nil, err
		}
		if result.DeepMergedConfig["name"] != name {
			return nil, fmt.Errorf("%w: %s: export of a shared stack requires explicit parent names", errUtils.ErrInvalidStackManifest, input.path)
		}
		parents[input.path] = result.DeepMergedConfig
	}
	return parents, nil
}

// Scope parent defaults to their own instances. Combining the globals first
// would leak one parent's defaults into its siblings.
func composeExport(config *schema.AtmosConfiguration, name string, parents map[string]map[string]any) (manifest.Document, error) {
	groups := map[string]any{}
	doc := manifest.Document{Name: name, Config: map[string]any{"name": name, "components": groups}}
	state := exportState{config: config, owners: map[string]string{}}
	for _, path := range slices.Sorted(maps.Keys(parents)) {
		parent := parents[path]
		defaults := maps.Clone(parent)
		for _, key := range []string{"components", "import", "name"} {
			delete(defaults, key)
		}
		for _, key := range slices.Sorted(maps.Keys(defaults)) {
			if key != "vars" && key != "settings" {
				return doc, fmt.Errorf("%w: %s: unsupported shared stack field %s", errUtils.ErrInvalidStackManifest, path, key)
			}
		}
		kinds, _ := parent["components"].(map[string]any)
		for _, kind := range slices.Sorted(maps.Keys(kinds)) {
			if groups[kind] == nil {
				groups[kind] = map[string]any{}
			}
			members, _ := kinds[kind].(map[string]any)
			if err := state.appendGroup(groups[kind].(map[string]any), members, defaults, path, kind); err != nil {
				return doc, err
			}
		}
	}
	return doc, nil
}

type exportState struct {
	config *schema.AtmosConfiguration
	owners map[string]string
}

func (state exportState) appendGroup(group, members, defaults map[string]any, path, kind string) error {
	for _, name := range slices.Sorted(maps.Keys(members)) {
		instance, _ := members[name].(map[string]any)
		value, err := merge.Merge(state.config, []map[string]any{defaults, instance})
		if err != nil {
			return err
		}
		id := kind + "/" + name
		if previous, ok := group[name].(map[string]any); ok {
			if !componentcfg.ConfigsEqual([]map[string]any{previous, value}) {
				return fmt.Errorf("%w: conflicting %s in %s and %s", errUtils.ErrInvalidStackManifest, id, state.owners[id], path)
			}
			continue
		}
		group[name], state.owners[id] = value, path
	}
	return nil
}

func exportParentMatches(config *schema.AtmosConfiguration, input stackManifestInput, name string) (bool, error) {
	if input.document != nil && input.document.Name != "" {
		return input.document.Name == name, nil
	}
	other := *config
	other.StackConfigFilesAbsolutePaths = []string{input.path}
	stacks, err := ExecuteDescribeStacksWithOptions(&other, name, nil, nil, nil, false, false, false, true, nil, nil, true, DescribeStacksErrorOptions{StaticOnly: true})
	_, ok := stacks[name]
	return ok, err
}

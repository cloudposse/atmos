package exec

import (
	"context"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	stackexport "github.com/cloudposse/atmos/pkg/stack/export"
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
	doc, err := stackexport.Compose(name, parents, func(path string, parent map[string]any) (map[string]any, error) {
		resolved, _, err := ProcessStackConfig(config, config.StacksBaseAbsolutePath, config.TerraformDirAbsolutePath, config.HelmfileDirAbsolutePath, config.PackerDirAbsolutePath, config.AnsibleDirAbsolutePath, path, parent, false, false, "", map[string]map[string][]string{}, nil, true)
		return resolved, err
	})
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

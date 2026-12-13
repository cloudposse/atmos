package exec

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
	u "github.com/cloudposse/atmos/pkg/utils"
)

type stackManifestInput struct {
	path     string
	document *manifest.Document
	multiple bool
}

func (input stackManifestInput) key(base string) string {
	key := cfg.StackFileName(base, input.path)
	if manifest.IsHCL(input.path) {
		key = strings.TrimSuffix(key, manifest.HCLExtension)
	}
	if input.multiple {
		key += "#" + input.document.Name
	}
	return key
}

// manifestKeys checks file identity before workers write caches or provenance.
func manifestKeys(inputs []stackManifestInput, stacksBasePath string) ([]string, error) {
	keys := make([]string, len(inputs))
	owners := make(map[string]string, len(inputs))
	for i, input := range inputs {
		key := input.key(stacksBasePath)
		if previous, found := owners[key]; found && previous != input.path {
			return nil, fmt.Errorf("%w: %q and %q share stack manifest key %q", errUtils.ErrInvalidStackManifest, previous, input.path, key)
		}
		owners[key] = input.path
		keys[i] = key
	}
	return keys, nil
}

func readManifestSource(path string, uncached bool, options *StackLoadOptions) (string, error) {
	if options != nil && options.Reader != nil {
		return readStackSource(options.Reader, path)
	}
	if uncached {
		return GetFileContentWithoutCache(path)
	}
	return GetFileContent(path)
}

func expandManifestInputs(paths []string, uncached, ignoreMissing bool, options *StackLoadOptions) ([]stackManifestInput, error) {
	inputs := make([]stackManifestInput, 0, len(paths))
	for _, path := range paths {
		input := stackManifestInput{path: path}
		if !manifest.IsHCL(path) {
			inputs = append(inputs, input)
			continue
		}
		source, err := readManifestSource(path, uncached, options)
		if err != nil {
			if ignoreMissing {
				inputs = append(inputs, input)
				continue
			}
			return nil, err
		}
		docs, err := manifest.DecodeHCL(path, source)
		if err != nil {
			return nil, err
		}
		for i := range docs {
			inputs = append(inputs, stackManifestInput{path: path, document: &docs[i], multiple: len(docs) > 1})
		}
	}
	return inputs, nil
}

func (input stackManifestInput) options(base *StackLoadOptions) *StackLoadOptions {
	if input.document == nil {
		return base
	}
	var opts StackLoadOptions
	if base != nil {
		opts = *base
	}
	opts.input = input
	return &opts
}

func manifestSource(path string, uncached bool, options *StackLoadOptions) (string, u.PositionMap, error) {
	if options != nil && options.input.path == path && options.input.document != nil {
		doc := options.input.document
		text, err := yaml.Marshal(doc.Config)
		return string(text), doc.Positions, err
	}
	source, err := readManifestSource(path, uncached, options)
	if err != nil || !manifest.IsHCL(path) {
		return source, nil, err
	}
	docs, err := manifest.DecodeHCL(path, source)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, err)
	}
	if len(docs) != 1 {
		return "", nil, fmt.Errorf("%w: %s: an import must identify a single stack manifest, found %d stacks", errUtils.ErrInvalidStackManifest, path, len(docs))
	}
	text, err := yaml.Marshal(docs[0].Config)
	return string(text), docs[0].Positions, err
}

func trimStackSuffix(path string, suffixes ...string) string {
	for _, suffix := range suffixes {
		if name, ok := strings.CutSuffix(path, suffix); ok {
			return name
		}
	}
	return path
}

func localStackImportMatches(pattern string) ([]string, error) {
	paths, err := u.GetGlobMatches(pattern)
	return manifest.FilterStackPaths(paths), err
}

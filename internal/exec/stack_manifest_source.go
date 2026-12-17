package exec

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/literalsource"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	u "github.com/cloudposse/atmos/pkg/utils"
)

type stackManifestInput struct {
	path     string
	document *manifest.Document
	multiple bool
	computed bool
}

func (input stackManifestInput) key(base string) string {
	if base == "" {
		base = filepath.Dir(input.path)
	}
	relative := u.TrimBasePathFromPath(base+"/", input.path)
	key := trimStackSuffix(relative, u.DefaultStackConfigFileExtension, u.YmlFileExtension, manifest.HCLExtension, manifest.StarExtension)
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
		if !manifest.IsNative(path) {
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
		docs, err := decodeNativeSource(path, source, uncached, options)
		if err != nil {
			return nil, err
		}
		for i := range docs {
			inputs = append(inputs, stackManifestInput{path: path, document: &docs[i], multiple: len(docs) > 1})
		}
	}
	return inputs, nil
}

// addScriptStackInputs removes explicitly replaced manifests before they can
// resolve imports, while retaining unnamed manifests for per-component naming.
func addScriptStackInputs(inputs []stackManifestInput, base string, config *schema.AtmosConfiguration, options *StackLoadOptions) ([]stackManifestInput, error) {
	if config == nil || len(config.ScriptStacks) == 0 {
		return inputs, nil
	}
	delims, err := delimiters.Parse(config.Templates.Settings.Delimiters)
	if err != nil {
		return nil, err
	}
	dir, err := scriptManifestDirectory(base, inputs)
	if err != nil {
		return nil, err
	}
	inputs = slices.DeleteFunc(inputs, func(input stackManifestInput) bool {
		name := input.explicitName(config, options, delims)
		return config.ScriptStacks[name] != nil
	})
	for _, name := range slices.Sorted(maps.Keys(config.ScriptStacks)) {
		path := filepath.Join(dir, name+".yaml")
		doc := &manifest.Document{Name: name, Config: config.ScriptStacks[name]}
		input := stackManifestInput{path: path, document: doc, computed: true}
		// The script has already evaluated this identifier. Protect it while
		// the rest of the manifest passes through template processing.
		if protected := computedManifestName(config, path, name); protected != name {
			doc.Name = protected
			doc.Config = maps.Clone(doc.Config)
			doc.Config[cfg.NameSectionName] = doc.Name
		}
		inputs = append(inputs, input)
	}
	return inputs, nil
}

// computedManifestName preserves identifiers that manifest evaluation could reinterpret.
func computedManifestName(config *schema.AtmosConfiguration, path, name string) string {
	if resolved, err := cfg.StaticStackManifestName(config, path, name); err != nil || resolved != name {
		return literalsource.Encode(name)
	}
	return name
}

// Keep inputs with unresolved names or unreadable source so normal loader
// diagnostics, including missing-file and policy handling, remain in effect.
func (input stackManifestInput) explicitName(config *schema.AtmosConfiguration, options *StackLoadOptions, delims delimiters.Delimiters) string {
	if input.document != nil {
		name, err := cfg.StaticStackManifestName(config, input.path, input.document.Name)
		if err != nil {
			return ""
		}
		return name
	}
	source, err := readManifestSource(input.path, config.TrackProvenance, options)
	if err != nil {
		return ""
	}
	name, _ := cfg.ExplicitYAMLManifestName(source, delims)
	return name
}

// The merge pipeline uses physical paths for imports, provenance and inventory
// keys. Select a vacant directory without creating it, so an authored manifest
// can never be mistaken for a computed document or overwritten in the result.
func scriptManifestDirectory(base string, inputs []stackManifestInput) (string, error) {
	dir := filepath.Join(base, ".atmos-script")
	for i := 1; ; i++ {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			// A reader may provide a discovered file absent from the checkout.
			prefix := dir + string(filepath.Separator)
			if !slices.ContainsFunc(inputs, func(input stackManifestInput) bool {
				return strings.HasPrefix(filepath.Clean(input.path), prefix)
			}) {
				return dir, nil
			}
		} else if err != nil {
			return "", fmt.Errorf("%w: inspect computed manifest directory %q: %w", errUtils.ErrInvalidStackManifest, dir, err)
		}
		dir = filepath.Join(base, fmt.Sprintf(".atmos-script-%d", i))
	}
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
	if err != nil || !manifest.IsNative(path) {
		return source, nil, err
	}
	docs, err := decodeNativeSource(path, source, uncached, options)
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

// Explicit names are handled by manifest collection. A nameless manifest can
// also produce the same logical stack through its per-component name pattern.
func shadowedScriptComponent(config *schema.AtmosConfiguration, logical, explicit string) bool {
	return explicit == "" && config != nil && config.ScriptStacks[logical] != nil
}

func decodeNativeSource(path, source string, uncached bool, options *StackLoadOptions) ([]manifest.Document, error) {
	ctx := context.Background()
	if options != nil && options.Context != nil {
		ctx = options.Context
	}
	return manifest.DecodeNative(ctx, path, source, func(module string) (string, error) { return readManifestSource(module, uncached, options) })
}

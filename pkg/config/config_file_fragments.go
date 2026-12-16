package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
	goyaml "go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// configFileFragmentsBehavior is the edition transition that loads the atmos.d/.atmos.d fragments
// next to a config file selected with --config, as the same file loads them when Atmos discovers
// it. Earlier pins keep ignoring those fragments.
const configFileFragmentsBehavior = "config.config_file_fragments"

// errWrapPathFormat wraps a sentinel error with the path it concerns and the underlying error.
const errWrapPathFormat = "%w: %s: %w"

// mergeConfigFileFragments loads the atmos.d/.atmos.d fragments in the directory of a --config
// file, before the file itself merges, so the file's own settings take precedence over its
// fragments. The edition pin is read from the flag, the environment, the file, and the files
// merged before it, in that order. A fragment that fails to parse fails the load.
//
// It reports which path settings the fragments declare, so the caller can anchor their relative values
// to this file's directory before the file's own declarations apply.
func mergeConfigFileFragments(configPath string, content []byte, v *viper.Viper) (fragmentPathDeclarations, error) {
	pin, err := configFileEditionPin(content, v)
	if err != nil {
		return fragmentPathDeclarations{}, fmt.Errorf(errWrapPathFormat, errUtils.ErrMergeConfiguration, configPath, err)
	}
	enabled, err := edition.BehaviorChanged(pin, configFileFragmentsBehavior)
	if err != nil {
		return fragmentPathDeclarations{}, fmt.Errorf(errWrapPathFormat, errUtils.ErrMergeConfiguration, configPath, err)
	}
	if !enabled {
		return fragmentPathDeclarations{}, nil
	}
	configDir := filepath.Dir(configPath)
	if shouldExcludePathForTesting(configDir) {
		return fragmentPathDeclarations{}, nil
	}
	// Only the file's own directory is searched: the file was named explicitly, so the fragments at
	// the working directory's Git root are not part of its configuration.
	declared, err := mergeFragmentsBelow(configDir, v)
	if err != nil {
		return fragmentPathDeclarations{}, fmt.Errorf(errWrapPathFormat, errUtils.ErrMergeConfiguration, configPath, err)
	}
	log.Debug("Merged config file fragments", "path", configDir)
	return declared, nil
}

// fragmentPathDeclarations reports the path settings a set of config fragments declares.
type fragmentPathDeclarations struct {
	basePath         bool
	profilesBasePath bool
}

// mergeFragmentsBelow loads the fragments of a directory into a scratch configuration and merges the
// result into v as ordinary values. Loading them straight into v would store the value of a YAML
// function, such as `!env`, as a Viper override, which no file merged afterwards could replace.
// The scratch configuration shares v's merged-file tracking, so the fragments are still recorded.
func mergeFragmentsBelow(configDir string, v *viper.Viper) (fragmentPathDeclarations, error) {
	fragments := viper.New()
	fragments.SetConfigType(yamlType)
	defer mergedFilesReg.attach(v, fragments)()

	// The scratch configuration reads `commands: !unset` as an empty list, so the reset is noted here. The
	// other keys the fragments unset are noted too: the scratch configuration does not hold the values of the
	// files merged before the fragments, so removing a key there leaves those values in place.
	commandsReset := false
	var unsetPaths []string
	trackReset := func(path string, v *viper.Viper) error {
		if content, readErr := os.ReadFile(path); readErr == nil {
			commandsReset = commandsReset || commandsAreUnset(content)
			unsetPaths = append(unsetPaths, unsetKeyPaths(content)...)
		}
		return mergeConfigFile(path, v)
	}
	if err := loadAtmosDFromDirectoryWithMerge(configDir, fragments, trackReset); err != nil {
		return fragmentPathDeclarations{}, err
	}
	yamlBytes, err := marshalViperToYAML(fragments)
	if err != nil {
		return fragmentPathDeclarations{}, err
	}
	// An earlier YAML-function value is a Viper override that the merge below does not replace, even when the
	// fragment declares the same literal, so it is found before the merge.
	declarations := fragmentPathDeclarations{
		basePath:         fragments.IsSet("base_path") && !overrideShadows(v, "base_path"),
		profilesBasePath: fragments.IsSet("profiles.base_path") && !overrideShadows(v, "profiles.base_path"),
	}
	// A key the fragments unset is removed from the earlier files' values first. The scratch configuration
	// holds the key again only when a later fragment set it, and the merge below then restores that value.
	for _, path := range unsetPaths {
		deleteViperKey(v, path)
	}
	if err := v.MergeConfig(bytes.NewReader(yamlBytes)); err != nil {
		return fragmentPathDeclarations{}, errors.Join(errUtils.ErrMerge, err)
	}
	mergeFragmentCommands(v, fragments.Get(commandsKey), commandsReset)
	return declarations, nil
}

// unsetKeyPaths returns the dotted, lower-case paths of the keys that content sets to !unset, in document order.
// The top-level `commands` key is left out: the commands reset is handled separately. Content that is not a
// YAML mapping unsets nothing here; its own merge reports a parse error.
func unsetKeyPaths(content []byte) []string {
	var root goyaml.Node
	if goyaml.Unmarshal(content, &root) != nil || len(root.Content) == 0 {
		return nil
	}
	var paths []string
	collectUnsetPaths(root.Content[0], "", &paths)
	return paths
}

// collectUnsetPaths appends the paths of the !unset values in a mapping node and the mappings nested in it.
func collectUnsetPaths(node *goyaml.Node, prefix string, paths *[]string) {
	if node.Kind != goyaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		path := strings.ToLower(node.Content[i].Value)
		if prefix != "" {
			path = prefix + "." + path
		}
		value := node.Content[i+1]
		switch {
		case path == commandsKey:
			continue
		case value.Tag == u.AtmosYamlFuncUnset:
			*paths = append(*paths, path)
		default:
			collectUnsetPaths(value, path, paths)
		}
	}
}

// mergeFragmentCommands merges the commands the fragments define into v. Commands are arrays, which
// MergeConfig replaces rather than merges. A fragment that unsets them replaces the earlier commands with
// whatever the fragments define after the reset.
func mergeFragmentCommands(v *viper.Viper, commands any, reset bool) {
	switch {
	case reset && commands == nil:
		v.Set(commandsKey, []any{})
	case reset:
		v.Set(commandsKey, commands)
	case commands != nil:
		v.Set(commandsKey, mergeCommandArrays(v.Get(commandsKey), commands))
	}
}

// overrideShadows reports whether v holds a value for key that a value merged from a file cannot replace,
// which is how Viper stores the result of a YAML function. It writes a placeholder into the merged layer and
// checks whether it is visible; the placeholder is replaced by the merge that follows.
func overrideShadows(v *viper.Viper, key string) bool {
	const placeholder = "\x00atmos-fragment-probe"
	probe := any(placeholder)
	parts := strings.Split(key, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		probe = map[string]any{parts[i]: probe}
	}
	if err := v.MergeConfigMap(probe.(map[string]any)); err != nil {
		return false
	}
	return v.GetString(key) != placeholder
}

// configFileEditionPin returns the edition pin that applies to a --config file before it merges:
// the --edition flag or ATMOS_EDITION, then the file's own edition, then the edition of the files
// merged before it. A file that fails to parse here falls back to the earlier files' pin; the
// file's own merge reports the parse error. The file's own edition is the one its merge makes
// effective: a literal pin does not replace an earlier file's YAML-function pin, which Viper keeps
// as an override, so that earlier pin still applies.
func configFileEditionPin(content []byte, v *viper.Viper) (string, error) {
	fileConfig := viper.New()
	fileConfig.SetConfigType(yamlType)
	if err := fileConfig.ReadConfig(bytes.NewReader(content)); err != nil || !fileConfig.IsSet(editionKey) {
		fileConfig = viper.New()
		fileConfig.Set(editionKey, v.GetString(editionKey))
	} else if resolved, ok, err := editionFromEnvTag(content); err != nil {
		return "", err
	} else if ok {
		fileConfig.Set(editionKey, resolved)
	} else if isLiteralNode(topLevelEditionNode(content)) && overrideShadows(v, editionKey) {
		fileConfig.Set(editionKey, v.GetString(editionKey))
	}
	return resolveEditionPin(fileConfig), nil
}

// isLiteralNode reports whether a YAML node is a non-null scalar written without a custom tag, which merges
// as an ordinary value. A YAML function, such as `!env`, sets an override instead.
func isLiteralNode(node *goyaml.Node) bool {
	if node == nil || node.Kind != goyaml.ScalarNode || node.Tag == "!!null" {
		return false
	}
	return node.Tag == "" || strings.HasPrefix(node.Tag, "!!")
}

// editionFromEnvTag returns the value of a top-level `edition: !env NAME [default]` entry. Viper reads
// such an entry as the tag's argument, which is not a date, and the file's own merge resolves the tag
// only after the fragments have been selected, so the pin is resolved here. Only this tag is evaluated:
// other functions run once, when the file merges. It reports false for any other form of the entry, and
// returns a function policy denial, which must not be hidden by falling back to the tag's argument.
func editionFromEnvTag(content []byte) (string, bool, error) {
	node := topLevelEditionNode(content)
	if node == nil || node.Tag != u.AtmosYamlFuncEnv {
		return "", false, nil
	}
	// The same gate as any other scalar function of atmos.yaml, before the variable is read.
	if err := admission.FunctionValue(context.Background(), node.Tag, node.Tag+" "+node.Value); err != nil {
		return "", false, err
	}
	resolved, err := u.ProcessTagEnv(fmt.Sprintf(tagValueFormat, node.Tag, node.Value), nil)
	if err != nil {
		return "", false, fmt.Errorf(errorFormat, ErrExecuteYamlFunctions, u.AtmosYamlFuncEnv, node.Value, err)
	}
	return strings.TrimSpace(resolved), true, nil
}

// topLevelEditionNode returns the value node of the top-level `edition` key, or nil when the content is not a
// YAML mapping or has no such key. Content that is not valid YAML has no edition node here: the file's own
// merge reports the parse error.
func topLevelEditionNode(content []byte) *goyaml.Node {
	var root goyaml.Node
	if goyaml.Unmarshal(content, &root) != nil || len(root.Content) == 0 || root.Content[0].Kind != goyaml.MappingNode {
		return nil
	}
	mapping := root.Content[0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == editionKey {
			return mapping.Content[i+1]
		}
	}
	return nil
}

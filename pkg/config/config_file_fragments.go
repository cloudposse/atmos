package config

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
	goyaml "go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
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
	enabled, err := edition.BehaviorChanged(configFileEditionPin(content, v), configFileFragmentsBehavior)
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

	if err := loadAtmosDFromDirectory(configDir, fragments); err != nil {
		return fragmentPathDeclarations{}, err
	}
	yamlBytes, err := marshalViperToYAML(fragments)
	if err != nil {
		return fragmentPathDeclarations{}, err
	}
	if err := v.MergeConfig(bytes.NewReader(yamlBytes)); err != nil {
		return fragmentPathDeclarations{}, errors.Join(errUtils.ErrMerge, err)
	}
	// Commands are arrays, which MergeConfig replaces rather than merges.
	if commands := fragments.Get(commandsKey); commands != nil {
		v.Set(commandsKey, mergeCommandArrays(v.Get(commandsKey), commands))
	}
	return fragmentPathDeclarations{
		basePath:         fragments.IsSet("base_path"),
		profilesBasePath: fragments.IsSet("profiles.base_path"),
	}, nil
}

// configFileEditionPin returns the edition pin that applies to a --config file before it merges:
// the --edition flag or ATMOS_EDITION, then the file's own edition, then the edition of the files
// merged before it. A file that fails to parse here falls back to the earlier files' pin; the
// file's own merge reports the parse error.
func configFileEditionPin(content []byte, v *viper.Viper) string {
	fileConfig := viper.New()
	fileConfig.SetConfigType(yamlType)
	if err := fileConfig.ReadConfig(bytes.NewReader(content)); err != nil || !fileConfig.IsSet(editionKey) {
		fileConfig = viper.New()
		fileConfig.Set(editionKey, v.GetString(editionKey))
	} else if resolved, ok := editionFromEnvTag(content); ok {
		fileConfig.Set(editionKey, resolved)
	}
	return resolveEditionPin(fileConfig)
}

// editionFromEnvTag returns the value of a top-level `edition: !env NAME [default]` entry. Viper reads
// such an entry as the tag's argument, which is not a date, and the file's own merge resolves the tag
// only after the fragments have been selected, so the pin is resolved here. Only this tag is evaluated:
// other functions run once, when the file merges. It reports false for any other form of the entry.
func editionFromEnvTag(content []byte) (string, bool) {
	var root goyaml.Node
	if err := goyaml.Unmarshal(content, &root); err != nil || len(root.Content) == 0 || root.Content[0].Kind != goyaml.MappingNode {
		return "", false
	}
	mapping := root.Content[0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value != editionKey {
			continue
		}
		node := mapping.Content[i+1]
		if node.Tag != u.AtmosYamlFuncEnv {
			return "", false
		}
		resolved, err := u.ProcessTagEnv(fmt.Sprintf(tagValueFormat, node.Tag, node.Value), nil)
		if err != nil {
			return "", false
		}
		return strings.TrimSpace(resolved), true
	}
	return "", false
}

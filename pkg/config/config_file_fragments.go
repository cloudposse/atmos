package config

import (
	"bytes"
	"fmt"
	"path/filepath"

	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/edition"
	log "github.com/cloudposse/atmos/pkg/logger"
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
func mergeConfigFileFragments(configPath string, content []byte, v *viper.Viper) error {
	enabled, err := edition.BehaviorChanged(configFileEditionPin(content, v), configFileFragmentsBehavior)
	if err != nil {
		return fmt.Errorf(errWrapPathFormat, errUtils.ErrMergeConfiguration, configPath, err)
	}
	if !enabled {
		return nil
	}
	configDir := filepath.Dir(configPath)
	if shouldExcludePathForTesting(configDir) {
		return nil
	}
	// Only the file's own directory is searched: the file was named explicitly, so the fragments at
	// the working directory's Git root are not part of its configuration.
	if err := loadAtmosDFromDirectory(configDir, v); err != nil {
		return fmt.Errorf(errWrapPathFormat, errUtils.ErrMergeConfiguration, configPath, err)
	}
	log.Debug("Merged config file fragments", "path", configDir)
	return nil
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
	}
	return resolveEditionPin(fileConfig)
}

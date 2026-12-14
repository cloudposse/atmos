package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestMergeFiles_LoadsFragmentsNextToConfigFile verifies that a config file selected with --config
// loads the atmos.d and .atmos.d fragments in its own directory, below the file itself, as the same
// file does when Atmos discovers it.
func TestMergeFiles_LoadsFragmentsNextToConfigFile(t *testing.T) {
	tests := []struct {
		name         string
		edition      string
		envEdition   string
		fragment     string
		wantErr      error
		wantFragment bool
	}{
		{name: "unpinned projects load the fragments", wantFragment: true},
		{name: "pins on or after the transition load the fragments", edition: "2026-12-14", wantFragment: true},
		{name: "pins the day before the transition keep ignoring the fragments", edition: "2026-12-13"},
		{name: "earlier pins in the file keep ignoring the fragments", edition: "2026-12-01"},
		{name: "earlier pins from the environment keep ignoring the fragments", envEdition: "2026-12-01"},
		{name: "a malformed fragment fails the load", fragment: "settings: [unclosed\n", wantErr: errUtils.ErrMergeConfiguration},
		{name: "an invalid pin fails the load", envEdition: "not-a-date", wantErr: errUtils.ErrMergeConfiguration},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := isolateCandidateEnv(t)
			t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
			t.Setenv("ATMOS_EDITION", tt.envEdition)

			main := "base_path: \".\"\nstacks:\n  base_path: main-stacks\n"
			if tt.edition != "" {
				main += "edition: \"" + tt.edition + "\"\n"
			}
			fragment := tt.fragment
			if fragment == "" {
				fragment = "stacks:\n  base_path: fragment-stacks\ncomponents:\n  terraform:\n    base_path: fragment-components\n"
			}
			configFile := filepath.Join(project, "atmos.yaml")
			require.NoError(t, os.WriteFile(configFile, []byte(main), 0o600))
			require.NoError(t, os.MkdirAll(filepath.Join(project, "atmos.d"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(project, "atmos.d", "fragment.yaml"), []byte(fragment), 0o600))
			require.NoError(t, os.MkdirAll(filepath.Join(project, ".atmos.d"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(project, ".atmos.d", "hidden.yaml"), []byte("workflows:\n  base_path: hidden-workflows\n"), 0o600))

			v := viper.New()
			v.SetConfigType("yaml")
			_, _, err := mergeConfigFromCLIArgs(v, &schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{configFile}})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)

			// The config file always takes precedence over its fragments.
			assert.Equal(t, "main-stacks", v.GetString("stacks.base_path"))
			// The fragments at the working directory's Git root are not the config file's.
			assert.Nil(t, v.Get("commands"))
			if tt.wantFragment {
				assert.Equal(t, "fragment-components", v.GetString("components.terraform.base_path"))
				assert.Equal(t, "hidden-workflows", v.GetString("workflows.base_path"))
				return
			}
			assert.Empty(t, v.GetString("components.terraform.base_path"))
			assert.Empty(t, v.GetString("workflows.base_path"))
		})
	}
}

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

// writeFragmentProject writes a config file and one atmos.d fragment in dir.
func writeFragmentProject(t *testing.T, dir, main, fragment string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "atmos.d"), 0o755))
	configFile := filepath.Join(dir, "atmos.yaml")
	require.NoError(t, os.WriteFile(configFile, []byte(main), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.d", "fragment.yaml"), []byte(fragment), 0o600))
	return configFile
}

// TestMergeFiles_FragmentYAMLFunctionsStayBelowTheFile verifies that a fragment value produced by a YAML
// function does not outrank a literal value in the selected file, as a literal fragment value does not.
func TestMergeFiles_FragmentYAMLFunctionsStayBelowTheFile(t *testing.T) {
	project := isolateCandidateEnv(t)
	t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
	t.Setenv("ATMOS_EDITION", "")
	t.Setenv("FRAGMENT_WORKFLOWS", "fragment-workflows")
	t.Setenv("FRAGMENT_COMPONENTS", "fragment-components")
	configFile := writeFragmentProject(t, project,
		"base_path: \".\"\nworkflows:\n  base_path: main-workflows\n",
		"workflows:\n  base_path: !env FRAGMENT_WORKFLOWS\ncomponents:\n  terraform:\n    base_path: !env FRAGMENT_COMPONENTS\n")

	v := viper.New()
	v.SetConfigType("yaml")
	_, _, err := mergeConfigFromCLIArgs(v, &schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{configFile}})
	require.NoError(t, err)

	assert.Equal(t, "main-workflows", v.GetString("workflows.base_path"), "the file's literal value wins over a fragment function")
	assert.Equal(t, "fragment-components", v.GetString("components.terraform.base_path"), "a fragment function still supplies values the file omits")
}

// TestMergeFiles_FragmentCommandsMergeWithTheFilesCommands verifies fragment commands are kept next to the
// file's commands, with the file's command winning a name clash.
func TestMergeFiles_FragmentCommandsMergeWithTheFilesCommands(t *testing.T) {
	project := isolateCandidateEnv(t)
	t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
	t.Setenv("ATMOS_EDITION", "")
	configFile := writeFragmentProject(t, project,
		"base_path: \".\"\ncommands:\n  - name: shared\n    description: from file\n    steps: [\"echo file\"]\n",
		"commands:\n  - name: shared\n    description: from fragment\n    steps: [\"echo fragment\"]\n  - name: extra\n    description: only in fragment\n    steps: [\"echo extra\"]\n")

	v := viper.New()
	v.SetConfigType("yaml")
	_, _, err := mergeConfigFromCLIArgs(v, &schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{configFile}})
	require.NoError(t, err)

	commands, ok := v.Get("commands").([]any)
	require.True(t, ok)
	descriptions := map[string]string{}
	for _, entry := range commands {
		command, isMap := entry.(map[string]any)
		require.True(t, isMap)
		descriptions[command["name"].(string)], _ = command["description"].(string)
	}
	assert.Equal(t, map[string]string{"shared": "from file", "extra": "only in fragment"}, descriptions)
}

// TestConfigFileEditionPin_EnvTag verifies an edition pin written as an !env function selects the fragment
// behavior by its resolved date, not by the variable's name.
func TestConfigFileEditionPin_EnvTag(t *testing.T) {
	tests := []struct {
		name         string
		edition      string
		wantFragment bool
	}{
		{name: "a pin on the transition loads the fragments", edition: "2026-12-14", wantFragment: true},
		{name: "an earlier pin keeps ignoring the fragments", edition: "2026-12-13"},
		{name: "an unset variable with a default resolves the default", wantFragment: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := isolateCandidateEnv(t)
			t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
			t.Setenv("ATMOS_EDITION", "")
			t.Setenv("PROJECT_EDITION", tt.edition)
			main := "base_path: \".\"\nedition: !env PROJECT_EDITION 2026-12-14\n"
			configFile := writeFragmentProject(t, project, main, "components:\n  terraform:\n    base_path: fragment-components\n")

			v := viper.New()
			v.SetConfigType("yaml")
			_, _, err := mergeConfigFromCLIArgs(v, &schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{configFile}})
			require.NoError(t, err)

			if tt.wantFragment {
				assert.Equal(t, "fragment-components", v.GetString("components.terraform.base_path"))
				return
			}
			assert.Empty(t, v.GetString("components.terraform.base_path"))
		})
	}

	t.Run("other forms of the entry are not resolved", func(t *testing.T) {
		for _, content := range []string{"edition: 2026-12-14\n", "edition: !exec echo 2026-12-14\n", "other: 1\n", "- not a map\n", "key: [unclosed\n"} {
			_, ok, err := editionFromEnvTag([]byte(content))
			assert.NoError(t, err)
			assert.False(t, ok, content)
		}
	})
}

// TestMergeFiles_FragmentPathSettingsAnchorToTheirFile verifies that a fragment which declares base_path and
// profiles.base_path anchors them to its own config file's directory, and that a later file's own declaration
// still takes precedence over a fragment.
func TestMergeFiles_FragmentPathSettingsAnchorToTheirFile(t *testing.T) {
	root := isolateCandidateEnv(t)
	t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
	t.Setenv("ATMOS_EDITION", "")
	one := filepath.Join(root, "a")
	two := filepath.Join(root, "b")
	three := filepath.Join(root, "c")
	first := writeFragmentProject(t, one, "base_path: ./project-a\nprofiles:\n  base_path: profiles-a\n", "stacks:\n  base_path: stacks-a\n")
	second := writeFragmentProject(t, two, "stacks:\n  base_path: stacks-b\n", "base_path: ./project-b\nprofiles:\n  base_path: profiles-b\n")
	third := writeFragmentProject(t, three, "base_path: ./project-c\n", "base_path: ./ignored\n")

	v := viper.New()
	v.SetConfigType("yaml")
	dirs, err := mergeFiles(v, []string{first, second})
	require.NoError(t, err)
	assert.Equal(t, two, dirs.basePath, "the fragment's base_path anchors to the directory of its config file")
	assert.Equal(t, two, dirs.profilesBasePath, "the fragment's profiles.base_path anchors to the directory of its config file")
	assert.Equal(t, "./project-b", v.GetString("base_path"))

	v = viper.New()
	v.SetConfigType("yaml")
	dirs, err = mergeFiles(v, []string{first, third})
	require.NoError(t, err)
	assert.Equal(t, three, dirs.basePath)
	assert.Equal(t, one, dirs.profilesBasePath, "a file without profiles settings leaves the earlier anchor")
	assert.Equal(t, "./project-c", v.GetString("base_path"), "the file's own base_path wins over its fragment")
}

// TestMergeFiles_FragmentCommandsUnsetClearsEarlierCommands verifies that a fragment which unsets the commands
// clears the commands of the earlier --config files, while an ordinary empty list keeps them.
func TestMergeFiles_FragmentCommandsUnsetClearsEarlierCommands(t *testing.T) {
	tests := []struct {
		name         string
		fragment     string
		wantCommands int
	}{
		{name: "unset clears the earlier commands", fragment: "commands: !unset\n", wantCommands: 0},
		{name: "an empty list keeps the earlier commands", fragment: "commands: []\n", wantCommands: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := isolateCandidateEnv(t)
			t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
			t.Setenv("ATMOS_EDITION", "")
			first := writeFragmentProject(t, filepath.Join(root, "a"),
				"base_path: \".\"\ncommands:\n  - name: a\n    description: first\n    steps: [\"echo a\"]\n", "stacks:\n  base_path: s\n")
			second := writeFragmentProject(t, filepath.Join(root, "b"), "base_path: \".\"\n", tt.fragment)

			v := viper.New()
			v.SetConfigType("yaml")
			_, err := mergeFiles(v, []string{first, second})
			require.NoError(t, err)

			commands, _ := v.Get("commands").([]any)
			assert.Len(t, commands, tt.wantCommands)
		})
	}
}

// TestEditionFromEnvTag_RespectsFunctionPolicy verifies that reading the edition through !env is subject to
// the same function policy as any other !env value, and that a denial is returned, not swallowed.
func TestEditionFromEnvTag_RespectsFunctionPolicy(t *testing.T) {
	policyDir := t.TempDir()
	t.Setenv("ATMOS_POLICY_DIR", policyDir)
	manifest := "apiVersion: atmos/v1\nkind: Policy\nmetadata: {name: deny-env}\nspec:\n  policies:\n    guard:\n      on: function\n      action: deny\n      rule: \"input.name == 'env'\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(policyDir, "policy.yaml"), []byte(manifest), 0o600))
	t.Setenv("PROJECT_EDITION", "secret-value")

	_, _, err := editionFromEnvTag([]byte("edition: !env PROJECT_EDITION\n"))

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-value")
}

// TestMergeFiles_FragmentPathAnchorsFollowTheEffectiveValue verifies that a fragment's path declaration moves
// the anchor only when its value is the effective one: an earlier file's YAML-function value is a Viper
// override that an ordinary fragment value does not replace, so its anchor must stay.
func TestMergeFiles_FragmentPathAnchorsFollowTheEffectiveValue(t *testing.T) {
	root := isolateCandidateEnv(t)
	t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
	t.Setenv("ATMOS_EDITION", "")
	t.Setenv("PROJECT_A_BASE", "./project-a")
	t.Setenv("PROFILES_A_BASE", "profiles-a")
	one := filepath.Join(root, "a")
	two := filepath.Join(root, "b")
	first := writeFragmentProject(t, one, "base_path: !env PROJECT_A_BASE\nprofiles:\n  base_path: !env PROFILES_A_BASE\n", "stacks:\n  base_path: stacks-a\n")
	second := writeFragmentProject(t, two, "stacks:\n  base_path: stacks-b\n", "base_path: ./project-b\nprofiles:\n  base_path: profiles-b\n")

	v := viper.New()
	v.SetConfigType("yaml")
	dirs, err := mergeFiles(v, []string{first, second})
	require.NoError(t, err)

	assert.Equal(t, "./project-a", v.GetString("base_path"))
	assert.Equal(t, one, dirs.basePath, "the anchor stays with the file whose value is effective")
	assert.Equal(t, one, dirs.profilesBasePath)
}

// TestMergeFiles_FragmentPathAnchorsKeepAnEarlierOverrideWithTheSameValue verifies that a fragment which declares
// the same literal as an earlier file's YAML-function value does not take the anchor, because the earlier
// override is still the effective value, and that a fragment still takes it when no override is in the way.
func TestMergeFiles_FragmentPathAnchorsKeepAnEarlierOverrideWithTheSameValue(t *testing.T) {
	root := isolateCandidateEnv(t)
	t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
	t.Setenv("ATMOS_EDITION", "")
	t.Setenv("PROJECT_A_BASE", "./shared")
	t.Setenv("PROFILES_A_BASE", "profiles-shared")
	one := filepath.Join(root, "a")
	two := filepath.Join(root, "b")
	first := writeFragmentProject(t, one, "base_path: !env PROJECT_A_BASE\nprofiles:\n  base_path: !env PROFILES_A_BASE\n", "stacks:\n  base_path: s\n")
	second := writeFragmentProject(t, two, "stacks:\n  base_path: s\n", "base_path: ./shared\nprofiles:\n  base_path: profiles-shared\n")

	v := viper.New()
	v.SetConfigType("yaml")
	dirs, err := mergeFiles(v, []string{first, second})
	require.NoError(t, err)

	assert.Equal(t, "./shared", v.GetString("base_path"))
	assert.Equal(t, one, dirs.basePath, "the surviving override keeps its anchor")
	assert.Equal(t, one, dirs.profilesBasePath)

	// Negative path: without an earlier override, the same literal in a fragment moves the anchor.
	plain := writeFragmentProject(t, filepath.Join(root, "c"), "base_path: ./shared\nprofiles:\n  base_path: profiles-shared\n", "stacks:\n  base_path: s\n")
	v = viper.New()
	v.SetConfigType("yaml")
	dirs, err = mergeFiles(v, []string{plain, second})
	require.NoError(t, err)
	assert.Equal(t, two, dirs.basePath, "a fragment supplies the effective value when nothing overrides it")
	assert.Equal(t, two, dirs.profilesBasePath)
}

// TestEditionFromEnvTag_MalformedFunctionIsAnError verifies that a malformed `!env` pin is reported instead of
// being ignored.
func TestEditionFromEnvTag_MalformedFunctionIsAnError(t *testing.T) {
	_, ok, err := editionFromEnvTag([]byte("edition: !env\n"))

	require.Error(t, err)
	assert.ErrorIs(t, err, ErrExecuteYamlFunctions)
	assert.False(t, ok)
}

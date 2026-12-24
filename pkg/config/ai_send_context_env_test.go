package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel for the schema field this test reads.
var _ = schema.AISettings{SendContext: true}

func TestAISendContextEnvironmentBinding(t *testing.T) {
	tests := []struct {
		name string
		env  string
		file string
		want bool
	}{
		{name: "unset keeps the default off"},
		{name: "env turns sending on", env: "true", want: true},
		{name: "env false keeps it off", env: "false"},
		{name: "env false overrides the file", env: "false", file: "ai:\n  send_context: true\n"},
		{name: "env true overrides the file", env: "true", file: "ai:\n  send_context: false\n", want: true},
		{name: "file applies without env", file: "ai:\n  send_context: true\n", want: true},
		{name: "env 1 turns sending on", env: "1", want: true},
		{name: "legacy env yes turns sending on", env: "yes", want: true},
		{name: "legacy env YES turns sending on", env: "YES", want: true},
		{name: "legacy env no overrides the file", env: "no", file: "ai:\n  send_context: true\n"},
		{name: "unrecognized env value keeps it off", env: "maybe", file: "ai:\n  send_context: true\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("base_path: ./\n"+test.file), 0o644))
			t.Chdir(dir)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
			t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")
			// Isolate from a profile the developer has selected for another project.
			t.Setenv("ATMOS_PROFILE", "")
			require.NoError(t, os.Unsetenv("ATMOS_PROFILE"))
			t.Setenv("ATMOS_AI_SEND_CONTEXT", test.env)
			if test.env == "" {
				require.NoError(t, os.Unsetenv("ATMOS_AI_SEND_CONTEXT"))
			}

			atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)

			require.NoError(t, err)
			assert.Equal(t, test.want, atmosConfig.AI.SendContext)
		})
	}
}

// writeProfileWithImport writes a base atmos.yaml and a "work" profile whose atmos.yaml has an
// import, so the profile settings are applied by the profile overlay, and sets send_context in
// the profile to profileValue.
func writeProfileWithImport(t *testing.T, dir, profileValue string) {
	t.Helper()
	profileDir := filepath.Join(dir, "profiles", "work")
	require.NoError(t, os.MkdirAll(filepath.Join(profileDir, "imports"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"),
		[]byte("base_path: .\nprofiles:\n  base_path: profiles\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(profileDir, "imports", "extra.yaml"),
		[]byte("settings:\n  terminal:\n    max_width: 100\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(profileDir, "atmos.yaml"),
		[]byte("import:\n  - imports/extra.yaml\nai:\n  send_context: "+profileValue+"\n"), 0o644))
}

// TestAISendContextEnvironmentOverridesProfileWithImports verifies that ATMOS_AI_SEND_CONTEXT
// still wins over a selected profile that has imports, whose settings are written after the
// environment is first bound.
func TestAISendContextEnvironmentOverridesProfileWithImports(t *testing.T) {
	tests := []struct {
		name    string
		profile string
		env     string
		want    bool
	}{
		{name: "profile applies without env", profile: "true", want: true},
		{name: "env false overrides profile true", profile: "true", env: "false"},
		{name: "env true overrides profile false", profile: "false", env: "true", want: true},
		{name: "legacy env no overrides profile true", profile: "true", env: "no"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setupTestAdapters()
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("TEST_GIT_ROOT", dir)
			t.Setenv("ATMOS_PROFILE", "")
			require.NoError(t, os.Unsetenv("ATMOS_PROFILE"))
			t.Setenv("ATMOS_AI_SEND_CONTEXT", test.env)
			if test.env == "" {
				require.NoError(t, os.Unsetenv("ATMOS_AI_SEND_CONTEXT"))
			}
			viper.Reset()
			t.Cleanup(viper.Reset)
			writeProfileWithImport(t, dir, test.profile)

			info := schema.ConfigAndStacksInfo{ProfilesFromArg: []string{"work"}}
			atmosConfig, err := LoadConfig(&info)

			require.NoError(t, err)
			assert.Equal(t, 100, atmosConfig.Settings.Terminal.MaxWidth, "the profile import must be loaded")
			assert.Equal(t, test.want, atmosConfig.AI.SendContext)
		})
	}
}

// TestAISendContextEnvironmentFromConfigEnvSection verifies that ATMOS_AI_SEND_CONTEXT declared in
// the configuration's env section, which is promoted to the process environment during loading,
// applies like a real environment variable, and that a real one still wins.
func TestAISendContextEnvironmentFromConfigEnvSection(t *testing.T) {
	tests := []struct {
		name string
		real string
		want bool
	}{
		{name: "env section value applies", want: true},
		{name: "real environment wins over the env section", real: "false"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"),
				[]byte("base_path: ./\nenv:\n  ATMOS_AI_SEND_CONTEXT: \"yes\"\n"), 0o644))
			t.Chdir(dir)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
			t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")
			// Isolate from a profile the developer has selected for another project.
			t.Setenv("ATMOS_PROFILE", "")
			require.NoError(t, os.Unsetenv("ATMOS_PROFILE"))
			t.Setenv("ATMOS_AI_SEND_CONTEXT", test.real)
			if test.real == "" {
				require.NoError(t, os.Unsetenv("ATMOS_AI_SEND_CONTEXT"))
			}

			atmosConfig, err := InitCliConfig(schema.ConfigAndStacksInfo{}, false)

			require.NoError(t, err)
			assert.Equal(t, test.want, atmosConfig.AI.SendContext)
		})
	}
}

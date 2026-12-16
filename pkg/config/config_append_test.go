package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinel: the tests below read this field.
var _ = schema.Stacks{IncludedPaths: nil}

// writeAppendConfigFile writes one config file below dir, creating its directory.
func writeAppendConfigFile(t *testing.T, content string, elems ...string) string {
	t.Helper()
	path := filepath.Join(elems...)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// isolateAppendConfigEnv isolates the config discovery and returns an empty project directory.
func isolateAppendConfigEnv(t *testing.T) string {
	t.Helper()
	project := isolateCandidateEnv(t)
	t.Setenv("TEST_EXCLUDE_ATMOS_D", "")
	t.Setenv("ATMOS_EDITION", "")
	t.Setenv("ATMOS_BASE_PATH", "")
	return project
}

// TestLoadConfig_AppendExtendsTheInheritedList verifies that `!append` in atmos.yaml appends its items to the
// list that the earlier layers set, and is a plain list when nothing, or a value that is not a list, is
// inherited, on every load path: a discovered file, its atmos.d and imports, several --config files, and the
// fragments next to a --config file.
func TestLoadConfig_AppendExtendsTheInheritedList(t *testing.T) {
	const appendTwo = "stacks:\n  included_paths: !append\n    - two\n"
	const setOne = "stacks:\n  included_paths:\n    - one\n"

	t.Run("a single discovered file", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, "base_path: \".\"\n"+appendTwo, project, AtmosConfigFileName)
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, []string{"two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a discovered file appends to its atmos.d", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, "base_path: \".\"\n"+appendTwo, project, AtmosConfigFileName)
		writeAppendConfigFile(t, setOne, project, "atmos.d", "base.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a discovered file appends to its import", func(t *testing.T) {
		setupTestAdapters()
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, "base_path: \".\"\nimport:\n  - ./shared/base.yaml\n"+appendTwo, project, AtmosConfigFileName)
		writeAppendConfigFile(t, setOne, project, "shared", "base.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("an atmos.d fragment appends to an earlier fragment", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, "base_path: \".\"\n", project, AtmosConfigFileName)
		writeAppendConfigFile(t, setOne, project, "atmos.d", "a.yaml")
		writeAppendConfigFile(t, appendTwo, project, "atmos.d", "b.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a later --config file appends to an earlier one", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		first := writeAppendConfigFile(t, "base_path: \".\"\n"+setOne, project, "a", "atmos.yaml")
		second := writeAppendConfigFile(t, appendTwo, project, "b", "atmos.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{first, second}})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a --config file's fragment appends to an earlier file", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		first := writeAppendConfigFile(t, "base_path: \".\"\n"+setOne, project, "a", "atmos.yaml")
		second := writeAppendConfigFile(t, "settings:\n  list_merge_strategy: replace\n", project, "b", "atmos.yaml")
		writeAppendConfigFile(t, appendTwo, project, "b", "atmos.d", "fragment.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{first, second}})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a value that is not a list is replaced", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		first := writeAppendConfigFile(t, "base_path: \".\"\nstacks:\n  name_pattern: \"{stage}\"\n  included_paths: one\n", project, "a", "atmos.yaml")
		second := writeAppendConfigFile(t, appendTwo, project, "b", "atmos.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{first, second}})
		require.NoError(t, err)
		assert.Equal(t, []string{"two"}, atmosConfig.Stacks.IncludedPaths)
		assert.Equal(t, "{stage}", atmosConfig.Stacks.NamePattern, "the sibling keys of the appended list stay")
	})
}

// TestLoadConfig_AppendExtendsLowerSources verifies that `!append` in a file assembled apart from the
// configuration it merges into (a discovered file and its atmos.d) extends the lists of the sources below it,
// that a profile appends to the base configuration with and without its own imports, and that a --config
// file's literal list still replaces a list its fragment appends to.
func TestLoadConfig_AppendExtendsLowerSources(t *testing.T) {
	const appendTwo = "stacks:\n  included_paths: !append\n    - two\n"
	const setOne = "stacks:\n  included_paths:\n    - one\n"

	t.Run("a discovered file appends to the home configuration", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, setOne, os.Getenv("HOME"), ".atmos", AtmosConfigFileName)
		writeAppendConfigFile(t, "base_path: \".\"\n"+appendTwo, project, AtmosConfigFileName)
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a discovered file's atmos.d appends to the home configuration", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, setOne, os.Getenv("HOME"), ".atmos", AtmosConfigFileName)
		writeAppendConfigFile(t, "base_path: \".\"\n", project, AtmosConfigFileName)
		writeAppendConfigFile(t, appendTwo, project, "atmos.d", "b.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a profile appends to the base configuration", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, "base_path: \".\"\n"+setOne, project, AtmosConfigFileName)
		writeAppendConfigFile(t, appendTwo, project, "profiles", "dev", "settings.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{ProfilesFromArg: []string{"dev"}})
		require.NoError(t, err)
		assert.Equal(t, []string{"one", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a profile with imports appends to its imports", func(t *testing.T) {
		setupTestAdapters()
		project := isolateAppendConfigEnv(t)
		writeAppendConfigFile(t, "base_path: \".\"\n"+setOne, project, AtmosConfigFileName)
		writeAppendConfigFile(t, "import:\n  - ./extra.yaml\n"+appendTwo, project, "profiles", "dev", "settings.yaml")
		writeAppendConfigFile(t, "stacks:\n  included_paths:\n    - mid\n", project, "profiles", "dev", "extra.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{ProfilesFromArg: []string{"dev"}})
		require.NoError(t, err)
		assert.Equal(t, []string{"mid", "two"}, atmosConfig.Stacks.IncludedPaths)
	})

	t.Run("a --config file's literal list replaces its fragment's appended list", func(t *testing.T) {
		project := isolateAppendConfigEnv(t)
		first := writeAppendConfigFile(t, "base_path: \".\"\n"+setOne, project, "a", "atmos.yaml")
		second := writeAppendConfigFile(t, "stacks:\n  included_paths:\n    - three\n", project, "b", "atmos.yaml")
		writeAppendConfigFile(t, appendTwo, project, "b", "atmos.d", "fragment.yaml")
		t.Chdir(project)

		atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: []string{first, second}})
		require.NoError(t, err)
		assert.Equal(t, []string{"three"}, atmosConfig.Stacks.IncludedPaths)
	})
}

// TestAppendLayerHelpers covers the list, path, and import-context helpers of the `!append` resolution.
func TestAppendLayerHelpers(t *testing.T) {
	t.Run("the inherited list is copied and extended", func(t *testing.T) {
		inherited := []string{"one"}
		assert.Equal(t, []any{"one", "two"}, appendToInherited(inherited, []any{"two"}))
		assert.Equal(t, []string{"one"}, inherited, "the inherited list is not changed")
		assert.Equal(t, []any{"two"}, appendToInherited(nil, []any{"two"}))
		assert.Equal(t, []any{"two"}, appendToInherited("one", []any{"two"}))
	})

	t.Run("settings are looked up by dotted path", func(t *testing.T) {
		settings := map[string]any{"stacks": map[string]any{"included_paths": []any{"one"}, "name": "x"}}
		value, found := settingAt(settings, "stacks.included_paths")
		assert.True(t, found)
		assert.Equal(t, []any{"one"}, value)
		_, found = settingAt(settings, "stacks.name.deeper")
		assert.False(t, found, "a scalar has no keys")
		_, found = settingAt(settings, "stacks.missing")
		assert.False(t, found)
	})

	t.Run("tagged key paths", func(t *testing.T) {
		content := []byte("Stacks:\n  included_paths: !append [two]\ncommands: !append []\nlist:\n  - a: !append [x]\n")
		assert.Equal(t, []string{"stacks.included_paths"}, taggedKeyPaths(content, "!append"))
		assert.Nil(t, taggedKeyPaths([]byte("stacks: {}\n"), "!append"), "content without the tag")
		assert.Nil(t, taggedKeyPaths([]byte("x: !append [unclosed\n"), "!append"), "content that does not parse")
		assert.Nil(t, taggedKeyPaths([]byte("- !append [x]\n"), "!append"), "content that is not a mapping")
	})

	t.Run("the import context leaves out appended lists without anchors", func(t *testing.T) {
		content, err := importContextYAML([]byte("stacks:\n  included_paths: !append [two]\n  excluded_paths: !append &anchored [x]\n  name_pattern: \"{stage}\"\nlater: *anchored\n"))
		require.NoError(t, err)
		assert.NotContains(t, string(content), "included_paths")
		assert.Contains(t, string(content), "excluded_paths", "a list that holds an anchor is kept for its aliases")
		assert.Contains(t, string(content), "name_pattern")

		content, err = importContextYAML([]byte("stacks:\n  included_paths: !append [&item two]\nlater: *item\n"))
		require.NoError(t, err)
		assert.Contains(t, string(content), "included_paths", "an anchor inside the list keeps it too")
	})

	t.Run("a nil layer does nothing", func(t *testing.T) {
		assert.Nil(t, newAppendLayer(nil, []byte("stacks: {}\n")))
		var layer *appendLayer
		layer.captureLower()
		layer.forget()
		layer.resolve()
	})
}

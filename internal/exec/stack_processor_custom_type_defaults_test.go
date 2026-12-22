package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCustomComponentTypeDefaults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		stackConfig   map[string]any
		componentType string
		want          map[string]any
		wantErr       error
	}{
		{
			name:          "section absent",
			stackConfig:   map[string]any{},
			componentType: cfg.ContainerSectionName,
			want:          nil,
		},
		{
			name:          "section is null",
			stackConfig:   map[string]any{cfg.ContainerSectionName: nil},
			componentType: cfg.ContainerSectionName,
			want:          nil,
		},
		{
			name: "section returned without metadata",
			stackConfig: map[string]any{cfg.ContainerSectionName: map[string]any{
				"run":                   map[string]any{"restart": map[string]any{"policy": "unless-stopped"}},
				cfg.MetadataSectionName: map[string]any{"type": "abstract"},
			}},
			componentType: cfg.ContainerSectionName,
			want:          map[string]any{"run": map[string]any{"restart": map[string]any{"policy": "unless-stopped"}}},
		},
		{
			name:          "reserved stack section is never a type section",
			stackConfig:   map[string]any{cfg.VarsSectionName: map[string]any{"stage": "dev"}},
			componentType: cfg.VarsSectionName,
			want:          nil,
		},
		{
			name:          "non-map section is a config error",
			stackConfig:   map[string]any{cfg.EmulatorSectionName: "floci/aws"},
			componentType: cfg.EmulatorSectionName,
			wantErr:       errUtils.ErrInvalidConfig,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := customComponentTypeDefaults(tc.stackConfig, tc.componentType, "dev")
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestMergeCustomComponentTypeDefaults_ComponentWinsAndInputsUnchanged(t *testing.T) {
	t.Parallel()

	typeDefaults := map[string]any{
		"run":  map[string]any{"restart": map[string]any{"policy": "unless-stopped"}, "user": "app"},
		"vars": map[string]any{"managed_by": "Atmos"},
	}
	component := map[string]any{
		"image": "nginx:alpine",
		"run":   map[string]any{"user": "root"},
	}

	merged, err := mergeCustomComponentTypeDefaults(&schema.AtmosConfiguration{}, typeDefaults, component)
	require.NoError(t, err)

	run, ok := merged["run"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "root", run["user"], "the component value wins over the type default")
	assert.Equal(t, map[string]any{"policy": "unless-stopped"}, run["restart"], "non-conflicting type defaults are kept")
	assert.Equal(t, map[string]any{"managed_by": "Atmos"}, merged["vars"])
	assert.Equal(t, "nginx:alpine", merged["image"])

	// Result -> source isolation.
	run["user"] = "changed"
	assert.Equal(t, "root", component["run"].(map[string]any)["user"])
	assert.Equal(t, "app", typeDefaults["run"].(map[string]any)["user"])

	// Source -> result isolation.
	typeDefaults["vars"].(map[string]any)["managed_by"] = "changed"
	assert.Equal(t, "Atmos", merged["vars"].(map[string]any)["managed_by"])
}

func TestMergeCustomComponentTypeDefaults_NoDefaultsReturnsComponent(t *testing.T) {
	t.Parallel()

	component := map[string]any{"image": "nginx:alpine"}
	merged, err := mergeCustomComponentTypeDefaults(&schema.AtmosConfiguration{}, nil, component)
	require.NoError(t, err)
	assert.Equal(t, component, merged)
}

// TestCustomComponentTypeDefaults_StackProcessing verifies that the top-level
// `container:` and `emulator:` sections of a stack (including one that comes from
// an import) apply to every component of that type, beneath the component's own config.
func TestCustomComponentTypeDefaults_StackProcessing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, ".cache"))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks", "catalog"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`base_path: "."
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  name_template: "{{ .vars.stage }}"
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "catalog", "defaults.yaml"), []byte(`container:
  run:
    restart:
      policy: unless-stopped
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(`import:
  - catalog/defaults
vars:
  stage: dev
emulator:
  vars:
    managed_by: Atmos
components:
  container:
    api:
      image: localhost:5001/api:latest
    worker:
      image: localhost:5001/worker:latest
      run:
        restart:
          policy: "no"
  emulator:
    aws:
      driver: floci/aws
      vars:
        region: us-east-1
`), 0o600))
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)

	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	stacksMap, _, _, err := FindStacksMap(&ac, false)
	require.NoError(t, err)
	stack, ok := stacksMap["dev"].(map[string]any)
	require.True(t, ok, "stack 'dev' should be processed")
	components, ok := stack[cfg.ComponentsSectionName].(map[string]any)
	require.True(t, ok)

	containers, ok := components[cfg.ContainerSectionName].(map[string]any)
	require.True(t, ok)
	restartPolicy := func(name string) any {
		component, ok := containers[name].(map[string]any)
		require.Truef(t, ok, "container %q should be processed", name)
		run, ok := component["run"].(map[string]any)
		require.Truef(t, ok, "container %q should have a run section", name)
		restart, ok := run["restart"].(map[string]any)
		require.Truef(t, ok, "container %q should have run.restart", name)
		return restart["policy"]
	}
	assert.Equal(t, "unless-stopped", restartPolicy("api"), "the imported type default applies")
	assert.Equal(t, "no", restartPolicy("worker"), "the component value wins over the type default")

	emulators, ok := components[cfg.EmulatorSectionName].(map[string]any)
	require.True(t, ok)
	aws, ok := emulators["aws"].(map[string]any)
	require.True(t, ok)
	vars, ok := aws[cfg.VarsSectionName].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Atmos", vars["managed_by"], "the emulator type default applies")
	assert.Equal(t, "us-east-1", vars["region"], "the component's own vars are kept")
	assert.Equal(t, "dev", vars["stage"], "global vars still apply")
}

// TestCustomComponentTypeDefaults_StackProcessingRejectsNonMapSection verifies that a
// component-type section that is not a map fails stack processing with a clear error
// instead of being silently ignored.
func TestCustomComponentTypeDefaults_StackProcessingRejectsNonMapSection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, ".cache"))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(`base_path: "."
stacks:
  base_path: stacks
  included_paths: ["*.yaml"]
  name_template: "{{ .vars.stage }}"
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(`vars:
  stage: dev
container: not-a-map
components:
  container:
    api:
      image: localhost:5001/api:latest
`), 0o600))
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)

	ac, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	_, _, _, err = FindStacksMap(&ac, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	assert.Contains(t, err.Error(), "component-type section must be a map")
}

// TestMergeCustomComponentTypeDefaults_ListMergeStrategy verifies that the resolved list merge
// strategy (global, type, component) decides whether type-level list items survive the merge.
func TestMergeCustomComponentTypeDefaults_ListMergeStrategy(t *testing.T) {
	t.Parallel()

	appendSettings := map[string]any{"list_merge_strategy": "append"}
	tests := []struct {
		name     string
		global   string
		typeSet  map[string]any
		compSet  map[string]any
		expected []any
	}{
		{name: "default replaces", expected: []any{"timeout"}},
		{name: "component append keeps type items", compSet: appendSettings, expected: []any{"connection reset", "timeout"}},
		{name: "type append keeps type items", typeSet: appendSettings, expected: []any{"connection reset", "timeout"}},
		{name: "global append keeps type items", global: "append", expected: []any{"connection reset", "timeout"}},
		{
			name: "component replace overrides global append", global: "append",
			compSet:  map[string]any{"list_merge_strategy": "replace"},
			expected: []any{"timeout"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			typeDefaults := map[string]any{"retry": map[string]any{"conditions": []any{"connection reset"}}}
			if tt.typeSet != nil {
				typeDefaults["settings"] = tt.typeSet
			}
			component := map[string]any{"retry": map[string]any{"conditions": []any{"timeout"}}}
			if tt.compSet != nil {
				component["settings"] = tt.compSet
			}
			base := &schema.AtmosConfiguration{}
			base.Settings.ListMergeStrategy = tt.global

			merged, err := mergeCustomComponentTypeDefaults(base, typeDefaults, component)
			require.NoError(t, err)
			retry, ok := merged["retry"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tt.expected, retry["conditions"])
			assert.Equal(t, tt.global, base.Settings.ListMergeStrategy, "the caller's config is not mutated")
		})
	}
}

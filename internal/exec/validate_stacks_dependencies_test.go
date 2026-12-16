package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/scheduler/adapters"
	"github.com/cloudposse/atmos/pkg/schema"
)

// validateDependencyProject writes an isolated project with one stack manifest and returns its configuration.
func validateDependencyProject(t *testing.T, manifest, edition string) *schema.AtmosConfiguration {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks", "deploy"), 0o755))
	atmosYAML := "base_path: \".\"\n" +
		"stacks:\n  base_path: \"stacks\"\n  included_paths: [\"deploy/**/*\"]\n  name_pattern: \"{stage}\"\n" +
		"logs:\n  level: \"Warning\"\n"
	if edition != "" {
		atmosYAML = "edition: \"" + edition + "\"\n" + atmosYAML
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(atmosYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "deploy", "stack.yaml"), []byte(manifest), 0o644))

	isolateUserDirs(t)
	t.Chdir(dir)
	ClearBaseComponentConfigCache()
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return &atmosConfig
}

const dependencyManifestHeader = "vars:\n  stage: dev\ncomponents:\n  terraform:\n"

// TestValidateStacksReportsRequiredDependencyTargets verifies that validate stacks reports a required
// component dependency whose target is missing, abstract, or disabled, as graph commands do at runtime.
func TestValidateStacksReportsRequiredDependencyTargets(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		contains []string
	}{
		{
			name: "missing target",
			manifest: dependencyManifestHeader +
				"    app:\n      dependencies:\n        components:\n          - name: network\n",
			contains: []string{"component 'app' in the stack 'dev' requires the component 'network' in the stack 'dev'", "missing or abstract"},
		},
		{
			name: "abstract target",
			manifest: dependencyManifestHeader +
				"    network:\n      metadata:\n        type: abstract\n" +
				"    app:\n      dependencies:\n        components:\n          - name: network\n",
			contains: []string{"requires the component 'network'", "missing or abstract"},
		},
		{
			name: "disabled target",
			manifest: dependencyManifestHeader +
				"    network:\n      metadata:\n        enabled: false\n" +
				"    app:\n      dependencies:\n        components:\n          - name: network\n",
			contains: []string{"requires the component 'network'", "disabled"},
		},
		{
			name: "missing target in another stack",
			manifest: dependencyManifestHeader +
				"    app:\n      dependencies:\n        components:\n          - name: network\n            stack: prod\n",
			contains: []string{"requires the component 'network' in the stack 'prod'"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := validateDependencyProject(t, tt.manifest, "")
			err := ValidateStacksWithOptions(atmosConfig, WithDependencyValidation())
			require.Error(t, err)
			for _, want := range tt.contains {
				assert.Contains(t, err.Error(), want)
			}
		})
	}
}

// TestValidateStacksAcceptsSatisfiedDependencies verifies that dependencies the runtime accepts
// are not reported.
func TestValidateStacksAcceptsSatisfiedDependencies(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
	}{
		{
			name: "enabled target",
			manifest: dependencyManifestHeader +
				"    network: {}\n" +
				"    app:\n      dependencies:\n        components:\n          - name: network\n",
		},
		{
			name: "optional missing target",
			manifest: dependencyManifestHeader +
				"    app:\n      dependencies:\n        components:\n          - name: network\n            required: false\n",
		},
		{
			name: "templated required flag is not evaluated",
			manifest: dependencyManifestHeader +
				"    app:\n      dependencies:\n        components:\n          - name: network\n            required: \"{{ .vars.network_required }}\"\n",
		},
		{
			name: "templated duplicate that follows a required declaration defers the target",
			manifest: dependencyManifestHeader +
				"    app:\n      dependencies:\n        components:\n          - name: network\n" +
				"          - name: network\n            required: \"{{ .vars.network_required }}\"\n",
		},
		{
			name: "templated target stack is not evaluated",
			manifest: dependencyManifestHeader +
				"    app:\n      dependencies:\n        components:\n          - name: network\n            stack: \"{{ .vars.stage }}-shared\"\n",
		},
		{
			name: "disabled source component",
			manifest: dependencyManifestHeader +
				"    app:\n      metadata:\n        enabled: false\n      dependencies:\n        components:\n          - name: network\n",
		},
		{
			name: "legacy settings.depends_on only warns",
			manifest: dependencyManifestHeader +
				"    app:\n      settings:\n        depends_on:\n          1:\n            component: network\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := validateDependencyProject(t, tt.manifest, "")
			require.NoError(t, ValidateStacksWithOptions(atmosConfig, WithDependencyValidation()))
		})
	}
}

// TestValidateStacksDependencyValidationIsOptIn verifies that dependency targets are checked only when the
// caller asks for it (the validate stacks command does; describe affected does not) and only for editions
// that include the check.
func TestValidateStacksDependencyValidationIsOptIn(t *testing.T) {
	manifest := dependencyManifestHeader +
		"    app:\n      dependencies:\n        components:\n          - name: network\n"

	t.Run("without the option", func(t *testing.T) {
		atmosConfig := validateDependencyProject(t, manifest, "")
		require.NoError(t, ValidateStacks(atmosConfig))
	})

	t.Run("edition pinned before the check", func(t *testing.T) {
		atmosConfig := validateDependencyProject(t, manifest, "2026-12-01")
		require.NoError(t, ValidateStacksWithOptions(atmosConfig, WithDependencyValidation()))
	})

	t.Run("edition pinned after the check", func(t *testing.T) {
		atmosConfig := validateDependencyProject(t, manifest, "2026-12-31")
		require.Error(t, ValidateStacksWithOptions(atmosConfig, WithDependencyValidation()))
	})

	t.Run("invalid edition pin", func(t *testing.T) {
		atmosConfig := validateDependencyProject(t, manifest, "")
		atmosConfig.Edition = "not-a-date"
		require.Error(t, ValidateStacksWithOptions(atmosConfig, WithDependencyValidation()))
	})
}

// TestWithoutTemplatedRequiredFlags verifies that only entries with a templated `required` value are dropped,
// that other shapes pass through unchanged, and that the input is not modified.
func TestWithoutTemplatedRequiredFlags(t *testing.T) {
	templated := map[string]any{"name": "network", "required": "{{ .vars.network_required }}"}
	literal := map[string]any{"name": "dns", "required": false}
	app := map[string]any{
		cfg.DependenciesSectionName: map[string]any{"components": []any{templated, literal, "legacy"}},
	}
	stacks := map[string]any{
		"dev": map[string]any{cfg.ComponentsSectionName: map[string]any{cfg.TerraformComponentType: map[string]any{
			"app":          app,
			"plain":        map[string]any{"vars": map[string]any{}},
			"bad-deps":     map[string]any{cfg.DependenciesSectionName: map[string]any{"components": "not-a-list"}},
			"not-a-map":    "value",
			"deps-not-map": map[string]any{cfg.DependenciesSectionName: "value"},
		}}},
		"no-terraform": map[string]any{cfg.ComponentsSectionName: map[string]any{"helmfile": map[string]any{}}},
		"not-a-map":    "value",
	}

	filtered := withoutTemplatedRequiredFlags(stacks, "{{")

	components, ok := nestedMap(filtered["dev"], cfg.ComponentsSectionName, cfg.TerraformComponentType)
	require.True(t, ok)
	entries := components["app"].(map[string]any)[cfg.DependenciesSectionName].(map[string]any)["components"].([]any)
	require.Len(t, entries, 2)
	assert.Equal(t, literal, entries[0])
	assert.Equal(t, "legacy", entries[1])
	assert.Equal(t, "value", components["not-a-map"])
	assert.Equal(t, stacks["no-terraform"], filtered["no-terraform"])
	assert.Equal(t, "value", filtered["not-a-map"])

	// The input keeps every entry.
	original := app[cfg.DependenciesSectionName].(map[string]any)["components"].([]any)
	require.Len(t, original, 3)
	assert.Equal(t, templated, original[0])
	assert.Equal(t, "legacy", original[2])
}

// TestWithoutTemplatedRequiredFlags_EffectiveDeclaration verifies that the last declaration for a target is the
// effective one, whatever the order of a literal and a templated `required` value, and that other targets
// and stacks are unaffected.
func TestWithoutTemplatedRequiredFlags_EffectiveDeclaration(t *testing.T) {
	templated := map[string]any{"name": "network", "required": "{{ .vars.flag }}"}
	required := map[string]any{"component": "network"}
	otherStack := map[string]any{"name": "network", "stack": "prod"}
	otherKind := map[string]any{"name": "network", "kind": "helmfile"}
	literalLast := map[string]any{"name": "network", "required": false}

	tests := []struct {
		name    string
		entries []any
		want    []any
	}{
		{name: "templated after required defers the target", entries: []any{required, templated}, want: []any{}},
		{name: "literal after templated is the effective declaration", entries: []any{templated, literalLast}, want: []any{templated, literalLast}},
		{name: "other stack and kind are kept", entries: []any{otherStack, otherKind, templated}, want: []any{otherStack, otherKind}},
		{name: "entry without a component is kept", entries: []any{map[string]any{"kind": "terraform"}}, want: []any{map[string]any{"kind": "terraform"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := map[string]any{cfg.DependenciesSectionName: map[string]any{"components": tt.entries}}
			stacks := map[string]any{"dev": map[string]any{cfg.ComponentsSectionName: map[string]any{cfg.TerraformComponentType: map[string]any{"app": app}}}}

			filtered := withoutTemplatedRequiredFlags(stacks, "{{")

			components, ok := nestedMap(filtered["dev"], cfg.ComponentsSectionName, cfg.TerraformComponentType)
			require.True(t, ok)
			got := components["app"].(map[string]any)[cfg.DependenciesSectionName].(map[string]any)["components"].([]any)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestDependencyGraphMessages_AbortedGraph verifies that a graph whose nodes collide is reported rather than
// treated as a successful validation, and that the check still reports targets when the graph builds.
func TestDependencyGraphMessages_AbortedGraph(t *testing.T) {
	terraform := func(components map[string]any) map[string]any {
		return map[string]any{cfg.ComponentsSectionName: map[string]any{cfg.TerraformComponentType: components}}
	}
	// Component "app-dev" in stack "prod" and component "app" in stack "dev-prod" share the node ID "app-dev-prod".
	colliding := map[string]any{
		"prod":     terraform(map[string]any{"app-dev": map[string]any{}}),
		"dev-prod": terraform(map[string]any{"app": map[string]any{}}),
	}
	messages := dependencyGraphMessages(adapters.ValidateTerraformGraph(colliding, "{{"))
	require.Len(t, messages, 1)
	assert.Contains(t, messages[0], "cannot be built")

	missing := map[string]any{
		"dev": terraform(map[string]any{"app": map[string]any{
			cfg.DependenciesSectionName: map[string]any{"components": []any{map[string]any{"name": "network"}}},
		}}),
	}
	messages = dependencyGraphMessages(adapters.ValidateTerraformGraph(missing, "{{"))
	require.Len(t, messages, 1)
	assert.Contains(t, messages[0], "requires the component 'network'")

	assert.Empty(t, dependencyGraphMessages(nil))
}

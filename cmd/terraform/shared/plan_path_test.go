package shared

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestSelectRegisteredPlanPath(t *testing.T) {
	originalInit, originalDescribe := initCliConfig, executeDescribeStacks
	originalInteractive, originalSelect := isInteractiveFn, selectFromOptions
	t.Cleanup(func() {
		initCliConfig, executeDescribeStacks = originalInit, originalDescribe
		isInteractiveFn, selectFromOptions = originalInteractive, originalSelect
	})
	root := t.TempDir()
	dir := filepath.Join(root, "roots", "network")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	config := schema.AtmosConfiguration{BasePathAbsolute: root, TerraformDirAbsolutePath: filepath.Join(root, "roots")}
	initCliConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) { return config, nil }
	var loadErr error
	stacks := map[string]any{}
	executeDescribeStacks = func(*schema.AtmosConfiguration, string, []string, []string, []string, bool, bool, bool, bool, []string, auth.AuthManager) (map[string]any, error) {
		return stacks, loadErr
	}
	stack := func(entries map[string]any) map[string]any {
		return map[string]any{"components": map[string]any{"terraform": entries}}
	}
	stacks["dev"] = stack(map[string]any{
		"only-alias": map[string]any{"component": "network"},
		"abstract":   map[string]any{"component": "network", "metadata": map[string]any{"type": "abstract"}},
		"unrelated":  map[string]any{"component": "does-not-exist"},
	})
	cmd := &cobra.Command{Use: "plan"}
	cmd.Flags().Bool("ci", false, "")
	require.NoError(t, cmd.Flags().Set("ci", "false"))
	info := &schema.ConfigAndStacksInfo{ComponentFromArg: dir}
	name, selected, err := SelectPlanPath(cmd, info)
	require.NoError(t, err)
	require.Equal(t, "only-alias", name)
	require.Equal(t, "dev", selected)

	stacks["prod"] = stack(map[string]any{"network": map[string]any{}})
	isInteractiveFn = func() bool { return false }
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, errUtils.ErrAmbiguousComponentPath)
	isInteractiveFn = func() bool { return true }
	require.NoError(t, cmd.Flags().Set("ci", "true"))
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, errUtils.ErrAmbiguousComponentPath)
	require.NoError(t, cmd.Flags().Set("ci", "false"))
	selectFromOptions = func(_ string, _ string, choices []string) (string, error) {
		require.Equal(t, []string{"atmos terraform plan network -s prod", "atmos terraform plan only-alias -s dev"}, choices)
		return choices[0], nil
	}
	name, selected, err = SelectPlanPath(cmd, info)
	require.NoError(t, err)
	require.Equal(t, "network", name)
	require.Equal(t, "prod", selected)
	selectFromOptions = func(string, string, []string) (string, error) { return "", errUtils.ErrUserAborted }
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, errUtils.ErrUserAborted)

	delete(stacks, "prod")
	delete(stacks, "dev")
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, errUtils.ErrComponentNotInStack)
	t.Run("uninspectable registered path", func(t *testing.T) {
		loop := filepath.Join(config.TerraformDirAbsolutePath, "loop")
		if err := os.Symlink("loop", loop); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		stacks["broken"] = stack(map[string]any{"alias": map[string]any{"component": "loop"}})
		defer delete(stacks, "broken")
		_, _, err := SelectPlanPath(cmd, info)
		var pathErr *os.PathError
		require.ErrorAs(t, err, &pathErr)
		require.Equal(t, loop, pathErr.Path)
		require.ErrorIs(t, err, errUtils.ErrStatFile)
		require.NotErrorIs(t, err, errUtils.ErrComponentNotInStack)
	})
	stacks["stage"] = stack(map[string]any{"unit": map[string]any{"settings": map[string]any{"configuration": map[string]any{
		"provider": "terragrunt", schema.ConfigurationOwnedKey: true, "source": "roots/network/terragrunt.hcl",
	}}}})
	name, selected, err = SelectPlanPath(cmd, info)
	require.NoError(t, err)
	require.Equal(t, "unit", name)
	require.Equal(t, "stage", selected)

	unitFile := filepath.Join(dir, "terragrunt.hcl")
	require.NoError(t, os.WriteFile(unitFile, nil, 0o600))
	info.ComponentFromArg = unitFile
	name, _, err = SelectPlanPath(cmd, info)
	require.NoError(t, err)
	require.Equal(t, "unit", name)

	require.Empty(t, planSourcePath(&config, "unit", map[string]any{"settings": map[string]any{"configuration": map[string]any{
		"provider": "terragrunt", schema.ConfigurationOwnedKey: true,
	}}}, true))

	loadErr = errors.New("cannot read stack")
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, loadErr)
	info.ComponentFromArg = filepath.Join(root, "missing")
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, os.ErrNotExist)
	initCliConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) { return config, loadErr }
	_, _, err = SelectPlanPath(cmd, info)
	require.ErrorIs(t, err, loadErr)
}

func TestResolveTemplatedComponent(t *testing.T) {
	original := describeComponentFn
	t.Cleanup(func() { describeComponentFn = original })

	root := t.TempDir()
	config := schema.AtmosConfiguration{
		BasePathAbsolute:         root,
		TerraformDirAbsolutePath: filepath.Join(root, "components", "terraform"),
	}
	track := filepath.Join("components", "terraform", "prod")
	templated := map[string]any{"component": "{{ .settings.folder }}", "base_path": track}

	t.Run("renders only templated components with static templates", func(t *testing.T) {
		var calls []*e.ExecuteDescribeComponentParams
		describeComponentFn = func(params *e.ExecuteDescribeComponentParams) (map[string]any, error) {
			calls = append(calls, params)
			return map[string]any{"component": "vpc", "base_path": track}, nil
		}

		resolved := resolveTemplatedComponent(&config, "prod", "network", templated)
		require.Len(t, calls, 1)
		require.Equal(t, "network", calls[0].Component)
		require.Equal(t, "prod", calls[0].Stack)
		require.True(t, calls[0].ProcessTemplates)
		require.True(t, calls[0].StaticTemplatesOnly)
		require.False(t, calls[0].ProcessYamlFunctions)
		require.True(t, calls[0].AuthDisabled)
		require.Equal(t, filepath.Join(config.TerraformDirAbsolutePath, "prod", "vpc"), planSourcePath(&config, "network", resolved, true))

		plain := map[string]any{"component": "vpc"}
		require.Equal(t, plain, resolveTemplatedComponent(&config, "prod", "network", plain))
		require.Len(t, calls, 1, "a component without a template is not rendered")
	})

	t.Run("keeps the raw entry when rendering fails", func(t *testing.T) {
		describeComponentFn = func(*e.ExecuteDescribeComponentParams) (map[string]any, error) {
			return nil, errors.New("cannot render")
		}
		require.Equal(t, templated, resolveTemplatedComponent(&config, "prod", "network", templated))
	})
}

func TestSelectPlanPathMatchesTemplatedComponentInTrack(t *testing.T) {
	originalInit, originalDescribe, originalComponent := initCliConfig, executeDescribeStacks, describeComponentFn
	t.Cleanup(func() {
		initCliConfig, executeDescribeStacks, describeComponentFn = originalInit, originalDescribe, originalComponent
	})
	root := t.TempDir()
	dir := filepath.Join(root, "components", "terraform", "prod", "vpc")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	config := schema.AtmosConfiguration{BasePathAbsolute: root, TerraformDirAbsolutePath: filepath.Join(root, "components", "terraform")}
	track := filepath.Join("components", "terraform", "prod")
	initCliConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) { return config, nil }
	executeDescribeStacks = func(*schema.AtmosConfiguration, string, []string, []string, []string, bool, bool, bool, bool, []string, auth.AuthManager) (map[string]any, error) {
		return map[string]any{"prod": map[string]any{"components": map[string]any{"terraform": map[string]any{
			"network": map[string]any{"component": "{{ .settings.folder }}", "base_path": track},
		}}}}, nil
	}
	describeComponentFn = func(*e.ExecuteDescribeComponentParams) (map[string]any, error) {
		return map[string]any{"component": "vpc", "base_path": track}, nil
	}

	cmd := &cobra.Command{Use: "plan"}
	cmd.Flags().Bool("ci", false, "")
	name, stack, err := SelectPlanPath(cmd, &schema.ConfigAndStacksInfo{ComponentFromArg: dir})
	require.NoError(t, err)
	require.Equal(t, "network", name)
	require.Equal(t, "prod", stack)
}

func TestResolveTemplatedComponentDelimitersAndScope(t *testing.T) {
	original := describeComponentFn
	t.Cleanup(func() { describeComponentFn = original })

	tests := []struct {
		name         string
		projectDelim []string
		entry        map[string]any
		wantRender   bool
	}{
		{name: "default delimiters", entry: map[string]any{"component": "{{ .settings.folder }}"}, wantRender: true},
		{name: "project delimiters", projectDelim: []string{"[[", "]]"}, entry: map[string]any{"component": "[[ .settings.folder ]]"}, wantRender: true},
		{name: "project delimiters ignore the default pair", projectDelim: []string{"[[", "]]"}, entry: map[string]any{"component": "{{ .settings.folder }}"}},
		{
			name:         "component delimiters win over the project pair",
			projectDelim: []string{"[[", "]]"},
			entry: map[string]any{
				"component": "<% .settings.folder %>",
				"settings":  map[string]any{"templates": map[string]any{"settings": map[string]any{"delimiters": []any{"<%", "%>"}}}},
			},
			wantRender: true,
		},
		{
			name:         "component delimiters ignore the project pair",
			projectDelim: []string{"[[", "]]"},
			entry: map[string]any{
				"component": "[[ .settings.folder ]]",
				"settings":  map[string]any{"templates": map[string]any{"settings": map[string]any{"delimiters": []any{"<%", "%>"}}}},
			},
		},
		{name: "no template", entry: map[string]any{"component": "vpc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := schema.AtmosConfiguration{}
			config.Templates.Settings.Delimiters = tt.projectDelim
			var params *e.ExecuteDescribeComponentParams
			describeComponentFn = func(p *e.ExecuteDescribeComponentParams) (map[string]any, error) {
				params = p
				return map[string]any{"component": "vpc"}, nil
			}
			resolved := resolveTemplatedComponent(&config, "prod", "network", tt.entry)
			if !tt.wantRender {
				require.Nil(t, params)
				require.Equal(t, tt.entry, resolved)
				return
			}
			require.NotNil(t, params)
			require.Equal(t, "vpc", resolved["component"])
			// Only the folder-deciding field is requested, so unrelated live-data values are not rendered.
			require.Equal(t, [][]string{{"component"}}, params.ErrorOptions.EvaluationPaths)
			require.True(t, params.StaticTemplatesOnly)
		})
	}
}

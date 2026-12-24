package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestComputedStackInventoryShadowsOnlyItsDeclaredName(t *testing.T) {
	root := t.TempDir()
	disk := filepath.Join(root, "disk.yaml")
	catalog := filepath.Join(root, "catalog.yaml")
	require.NoError(t, os.WriteFile(disk, []byte("name: prod\ncomponents:\n  terraform:\n    old: {}\n"), 0o600))
	require.NoError(t, os.WriteFile(catalog, []byte("vars: {owner: imported}\n"), 0o600))
	shared := filepath.Join(root, "shared.yaml")
	require.NoError(t, os.WriteFile(shared, []byte("name: shared\ncomponents:\n  terraform:\n    other: {}\n"), 0o600))
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: root, StackConfigFilesAbsolutePaths: []string{disk, shared}, ScriptStacks: map[string]map[string]any{
		"prod": {"name": "prod", "import": []string{"catalog"}, "components": map[string]any{"terraform": map[string]any{"app": map[string]any{"vars": map[string]any{"replicas": 6}}}}},
	}}
	for _, static := range []bool{true, false} {
		got, err := ExecuteDescribeStacksWithEvalSections(config, "", nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: static}, nil)
		require.NoError(t, err)
		require.Contains(t, got, "shared")
		components := got["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)
		require.NotContains(t, components, "old")
		vars := components["app"].(map[string]any)["vars"].(map[string]any)
		require.Equal(t, 6, vars["replicas"])
		require.Equal(t, "imported", vars["owner"])
	}
}

func TestComputedStackInventoryShadowsImportedName(t *testing.T) {
	for _, name := range []string{"prod", "!literal prod"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			catalog := filepath.Join(root, "catalog.yaml")
			disk := filepath.Join(root, "disk.yaml")
			require.NoError(t, os.WriteFile(catalog, []byte("name: "+name+"\n"), 0o600))
			require.NoError(t, os.WriteFile(disk, []byte("import: [catalog]\ncomponents: {terraform: {old: {}}}\n"), 0o600))
			config := &schema.AtmosConfiguration{
				StacksBaseAbsolutePath:        root,
				StackConfigFilesAbsolutePaths: []string{disk},
				ScriptStacks: map[string]map[string]any{
					"prod": {"name": "prod", "components": map[string]any{"terraform": map[string]any{"app": map[string]any{}}}},
				},
			}
			for _, static := range []bool{true, false} {
				got, err := ExecuteDescribeStacksWithEvalSections(config, "", nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: static}, nil)
				require.NoError(t, err)
				require.Len(t, got, 1, "static=%t", static)
				require.Contains(t, got, "prod")
				components := got["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)
				require.Contains(t, components, "app")
				require.NotContains(t, components, "old", "static=%t", static)
			}
		})
	}
}

func TestComputedStackInventoryPreservesAuthoredManifestAtVirtualPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".atmos-script")
	require.NoError(t, os.Mkdir(dir, 0o700))
	disk := filepath.Join(dir, "prod.yaml")
	require.NoError(t, os.WriteFile(disk, []byte("name: shared\ncomponents:\n  terraform:\n    other: {}\n"), 0o600))
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: root, StackConfigFilesAbsolutePaths: []string{disk}, ScriptStacks: map[string]map[string]any{
		"prod": {"name": "prod", "import": []string{".atmos-script/prod"}, "components": map[string]any{"terraform": map[string]any{"app": map[string]any{}}}},
	}}
	for _, static := range []bool{true, false} {
		got, err := ExecuteDescribeStacksWithEvalSections(config, "", nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: static}, nil)
		require.NoError(t, err)
		require.Contains(t, got, "prod")
		require.Contains(t, got, "shared")
		prod := got["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)
		require.Contains(t, prod, "app")
		require.Contains(t, prod, "other")
	}
}

func TestComputedStackInventorySkipsOnlyShadowedImports(t *testing.T) {
	const hcl = `stack "prod" { import = ["broken-prod"] }
stack "shared" {
  components = {terraform = {other = {}}}
}
`
	for _, tc := range []struct{ filename, source string }{
		{"prod.yaml", "name: prod\nimport: [broken-prod]\n"},
		{"literal.yaml", "name: !literal prod\nimport: [broken-prod]\n"},
		{"bundle.atmos.hcl", hcl},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			root := t.TempDir()
			disk := filepath.Join(root, tc.filename)
			require.NoError(t, os.WriteFile(disk, []byte(tc.source), 0o600))
			config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: root, StackConfigFilesAbsolutePaths: []string{disk}, ScriptStacks: map[string]map[string]any{
				"prod": {"name": "prod", "components": map[string]any{"terraform": map[string]any{"app": map[string]any{}}}},
			}}
			for _, static := range []bool{true, false} {
				got, err := ExecuteDescribeStacksWithEvalSections(config, "", nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: static}, nil)
				require.NoError(t, err)
				require.Contains(t, got, "prod")
				if tc.filename == "bundle.atmos.hcl" {
					require.Contains(t, got, "shared")
				}
			}
			unrelated := filepath.Join(root, "unrelated.yaml")
			require.NoError(t, os.WriteFile(unrelated, []byte("name: unrelated\nimport: [broken-unrelated]\n"), 0o600))
			config.StackConfigFilesAbsolutePaths = append(config.StackConfigFilesAbsolutePaths, unrelated)
			_, err := ExecuteDescribeStacksWithEvalSections(config, "", nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{}, nil)
			require.ErrorContains(t, err, "broken-unrelated")
		})
	}
}

func TestComputedStackInventoryPreservesNameEndingInYML(t *testing.T) {
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: t.TempDir(), ScriptStacks: map[string]map[string]any{}}
	for _, name := range []string{"prod", "prod.yml"} {
		config.ScriptStacks[name] = map[string]any{
			"name": name, "components": map[string]any{"terraform": map[string]any{"app": map[string]any{}}},
		}
	}
	for _, static := range []bool{true, false} {
		stacks, err := ExecuteDescribeStacksWithEvalSections(config, "", nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: static}, nil)
		require.NoError(t, err)
		require.Len(t, stacks, 2)
		for _, name := range []string{"prod", "prod.yml"} {
			require.Contains(t, stacks, name)
			component := stacks[name].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["app"].(map[string]any)
			require.Equal(t, ".atmos-script/"+name, component["atmos_manifest"])
		}
	}
}

func TestComputedStackInventoryLiteralName(t *testing.T) {
	const name = "prod{{x}}"
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: t.TempDir(), ScriptStacks: map[string]map[string]any{
		name: {"name": name, "components": map[string]any{"terraform": map[string]any{"app": map[string]any{}}}},
	}}
	for _, static := range []bool{true, false} {
		for _, filter := range []string{"", name} {
			got, err := ExecuteDescribeStacksWithEvalSections(config, filter, nil, nil, nil, false, false, false, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: static}, nil)
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.Contains(t, got, name)
			require.Contains(t, got[name].(map[string]any)["components"].(map[string]any)["terraform"], "app")
			require.Equal(t, name, config.ScriptStacks[name]["name"])
		}
	}
}

func TestComputedStackInventoryNameWithLocals(t *testing.T) {
	const expression = "{{ .locals.stage }}"
	const name = "prod-" + expression
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: t.TempDir(), ScriptStacks: map[string]map[string]any{
		name: {
			"name":   name,
			"locals": map[string]any{"stage": "west"},
			"components": map[string]any{"terraform": map[string]any{"app": map[string]any{
				"vars": map[string]any{"region": expression},
			}}},
		},
	}}
	checkComputedStackRegion(t, config, name, expression, map[string]string{"app": name})
}

func TestComputedStackInventoryComponentDelimiters(t *testing.T) {
	const expr = "[[ .vars.stage ]]"
	const name = "prod-" + expr
	settings := map[string]any{"templates": map[string]any{"settings": map[string]any{"delimiters": []string{"[[", "]]"}}}}
	vars := map[string]any{"stage": "west", "region": expr}
	config := &schema.AtmosConfiguration{StacksBaseAbsolutePath: t.TempDir(), ScriptStacks: map[string]map[string]any{
		name: {"name": name, "components": map[string]any{"terraform": map[string]any{
			"app":      map[string]any{"settings": settings, "vars": vars},
			"override": map[string]any{"settings": settings, "vars": vars, "metadata": map[string]any{"terraform_workspace": name}},
		}}},
	}}
	checkComputedStackRegion(t, config, name, expr, map[string]string{"app": name, "override": "prod-west"})
}

func checkComputedStackRegion(t *testing.T, config *schema.AtmosConfiguration, name, expression string, workspaces map[string]string) {
	t.Helper()
	config.Templates.Settings.Enabled = true
	for _, tc := range []struct {
		mode       string
		static     bool
		wantRegion string
	}{
		{"static", true, expression},
		{"evaluated", false, "west"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			for _, filter := range []string{"", name} {
				got, err := ExecuteDescribeStacksWithEvalSections(config, filter, nil, nil, nil, false, !tc.static, !tc.static, true, nil, nil, nil, nil, DescribeStacksErrorOptions{StaticOnly: tc.static}, nil)
				require.NoError(t, err)
				require.Len(t, got, 1)
				require.Contains(t, got, name)
				components := got[name].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)
				for component, workspace := range workspaces {
					app := components[component].(map[string]any)
					require.Equal(t, name, app["atmos_stack"])
					require.Equal(t, name, app["stack"])
					require.Equal(t, ".atmos-script/"+name, app["atmos_manifest"])
					require.Equal(t, ".atmos-script/"+name, app["atmos_stack_file"])
					if !tc.static {
						require.Equal(t, workspace, app["workspace"])
					}
					vars := app["vars"].(map[string]any)
					require.Equal(t, tc.wantRegion, vars["region"])
				}
				require.Equal(t, name, config.ScriptStacks[name]["name"])
			}
		})
	}
}

func TestScriptManifestDirectoryInspectionError(t *testing.T) {
	// An embedded NUL makes Lstat fail even when running as root.
	base := t.TempDir() + "\x00"
	_, err := scriptManifestDirectory(base, nil)
	require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	var cause *os.PathError
	require.ErrorAs(t, err, &cause)
	require.Equal(t, filepath.Join(base, ".atmos-script"), cause.Path)
}

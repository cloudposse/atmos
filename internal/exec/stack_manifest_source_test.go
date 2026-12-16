package exec

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
)

func TestHCLManifestImportsAndNamedStacks(t *testing.T) {
	root, err := filepath.Abs("testdata/native-hcl")
	require.NoError(t, err)
	config := &schema.AtmosConfiguration{}
	result, err := ProcessYAMLConfigFileWithOptions(config, root, filepath.Join(root, "prod.atmos.hcl"), StackLoadOptions{})
	require.NoError(t, err)
	mock := result.DeepMergedConfig["components"].(map[string]any)["terraform"].(map[string]any)["mock"].(map[string]any)
	require.Equal(t, map[string]any{"foo": "prod foo", "bar": "hcl settings bar", "baz": "prod baz"}, mock["vars"])

	// The compound suffix is stripped from the default stack name.
	_, unnamed, _, _, err := ProcessYAMLConfigFiles(config, root, "", "", "", "", []string{filepath.Join(root, "prod.atmos.hcl")}, false, false, false)
	require.NoError(t, err)
	require.Contains(t, unnamed, "prod")

	// A YAML consumer resolves the same native HCL catalog through the shared resolver.
	path := filepath.Join(t.TempDir(), "stack.yaml")
	require.NoError(t, os.WriteFile(path, []byte("import: [catalog/settings.atmos.hcl]"), 0o600))
	result, err = ProcessYAMLConfigFileWithOptions(config, root, path, StackLoadOptions{})
	require.NoError(t, err)
	require.Contains(t, result.DeepMergedConfig["components"].(map[string]any)["terraform"], "mock")

	list, stacks, _, _, err := ProcessYAMLConfigFiles(config, root, "", "", "", "", []string{filepath.Join(root, "environments.atmos.hcl")}, false, false, false)
	require.NoError(t, err)
	require.Len(t, list, 2)
	for i, name := range []string{"dev-stack", "staging-stack"} {
		require.Equal(t, "environments#"+name, list[i].Name)
		require.Equal(t, name, stacks[list[i].Name].(map[string]any)["name"])
	}
}

// Independently authored manifests share a behavioral contract. Keeping only one
// format of each file in a project also exercises extensionless import resolution.
func TestStackManifestFormatParity(t *testing.T) {
	fixtures, err := filepath.Abs("testdata/stack-format-parity")
	require.NoError(t, err)
	t.Setenv("ATMOS_TEST_FORMAT_OWNER", "platform-team")

	formats := []string{".yaml", ".atmos.hcl"}
	for _, parent := range formats {
		for _, catalog := range formats {
			t.Run(parent+" imports "+catalog, func(t *testing.T) {
				root := t.TempDir()
				t.Chdir(root)
				t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
				t.Setenv("ATMOS_BASE_PATH", root)
				for _, dir := range []string{"stacks/catalog", "stacks/deploy", "components/terraform/app", "components/terraform/network"} {
					require.NoError(t, os.MkdirAll(dir, 0o700))
				}
				require.NoError(t, os.WriteFile("atmos.yaml", []byte(`base_path: .
stacks:
  base_path: stacks
  included_paths: ["deploy/**/*.yaml", "deploy/**/*.atmos.hcl"]
components:
  terraform:
    base_path: components/terraform
`), 0o600))
				for dest, source := range map[string]string{
					"stacks/deploy/entry" + parent:  "deploy" + parent,
					"stacks/catalog/base" + catalog: "catalog" + catalog,
				} {
					data, err := os.ReadFile(filepath.Join(fixtures, source))
					require.NoError(t, err)
					require.NoError(t, os.WriteFile(dest, data, 0o600))
				}

				resolved, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
					Component: "app", Stack: "production", ProcessTemplates: true, ProcessYamlFunctions: true,
				})
				require.NoError(t, err)
				require.Equal(t, "app", resolved["component"])
				require.Equal(t, map[string]any{
					"owner": "platform-team", "replicas": 3, "zones": []any{"c"},
					"tags": map[string]any{"team": "platform", "stage": "prod"},
					"cidr": "10.40.0.0/16",
				}, resolved["vars"])
				require.Equal(t, map[string]any{
					"components": []any{map[string]any{"name": "network"}},
				}, resolved["dependencies"])
			})
		}
	}
}

func TestRejectCollidingManifestKeys(t *testing.T) {
	root := t.TempDir()
	yamlPath := filepath.Join(root, "dev.yaml")
	hclPath := filepath.Join(root, "dev.atmos.hcl")
	require.NoError(t, os.WriteFile(yamlPath, []byte("name: yaml-dev\n"), 0o600))
	require.NoError(t, os.WriteFile(hclPath, []byte("stack \"hcl-dev\" {}\n"), 0o600))
	for _, files := range [][]string{{yamlPath, hclPath}, {hclPath, yamlPath}} {
		_, stacks, _, _, err := ProcessYAMLConfigFiles(&schema.AtmosConfiguration{}, root, "", "", "", "", files, false, false, false)
		require.ErrorContains(t, err, "dev.yaml")
		require.ErrorContains(t, err, "dev.atmos.hcl")
		require.Nil(t, stacks)
	}
}

func TestRecursiveImportOfMultiStackRoot(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "environments.atmos.hcl")
	require.NoError(t, os.WriteFile(path, []byte("stack \"dev\" { import = [\"catalog.yaml\"] }\nstack \"prod\" {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "catalog.yaml"), []byte("import: [environments.atmos.hcl]\n"), 0o600))
	_, stacks, _, _, err := ProcessYAMLConfigFiles(&schema.AtmosConfiguration{}, root, "", "", "", "", []string{path}, false, false, false)
	require.ErrorContains(t, err, "an import must identify a single stack manifest, found 2 stacks")
	require.Empty(t, stacks)
}

func TestStackManifestServiceParity(t *testing.T) {
	fixtures, err := filepath.Abs("testdata/stack-format-parity")
	require.NoError(t, err)
	sources := map[string][]byte{}
	for _, ext := range []string{".yaml", ".atmos.hcl", ".atmos.star"} {
		source, err := os.ReadFile(filepath.Join(fixtures, "service"+ext))
		require.NoError(t, err)
		sources["service"+ext] = source
	}
	docs, err := manifest.DecodeNative(t.Context(), "service.atmos.star", string(sources["service.atmos.star"]), nil)
	require.NoError(t, err)
	for ext, format := range map[string]string{".yaml": "yaml", ".atmos.hcl": "hcl"} {
		sources["export"+ext], err = manifest.Export(docs[0], format)
		require.NoError(t, err)
	}
	for file, src := range sources {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			t.Setenv("ATMOS_BASE_PATH", root)
			for _, dir := range []string{"stacks", "components/terraform/app", "components/terraform/network"} {
				require.NoError(t, os.MkdirAll(dir, 0o700))
			}
			require.NoError(t, os.WriteFile("atmos.yaml", []byte(`base_path: .
stacks:
  base_path: stacks
  included_paths: ["**/*.yaml", "**/*.atmos.hcl", "**/*.atmos.star"]
components:
  terraform:
    base_path: components/terraform
`), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join("stacks", file), src, 0o600))
			config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
			require.NoError(t, err)
			config.TrackProvenance = true
			original := stateGetter
			getter := NewMockTerraformStateGetter(gomock.NewController(t))
			stateGetter = getter
			t.Cleanup(func() { stateGetter = original })
			result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{AtmosConfig: &config, Component: "app", Stack: "production"})
			require.NoError(t, err)
			require.Equal(t, strings.Split(file, ".")[0], result.StackFile)
			require.Equal(t, "app", result.ComponentSection["component"])
			require.Equal(t, map[string]any{"components": []any{map[string]any{"name": "network"}}}, result.ComponentSection["dependencies"])
			vars := result.ComponentSection["vars"].(map[string]any)
			require.Equal(t, 3, vars["replicas"])
			require.Equal(t, "team", vars["owner"])
			require.Contains(t, fmt.Sprint(vars["id"]), "network production .id")
			dir := t.TempDir()
			t.Setenv("ATMOS_POLICY_DIR", dir)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "deny.yaml"), []byte(`apiVersion: atmos/v1
kind: Policy
metadata: {name: safety}
spec:
  policies:
    state:
      on: function
      action: deny
      rule: input.name == 'terraform.state'
`), 0o600))
			params := DescribeComponentContextParams{AtmosConfig: &config, Component: "app", Stack: "production", ProcessYamlFunctions: true}
			_, err = ExecuteDescribeComponentWithContext(params)
			require.ErrorIs(t, err, errUtils.ErrPolicyDenied)
			t.Setenv("ATMOS_POLICY_DIR", "")
			getter.EXPECT().GetState(gomock.Any(), gomock.Any(), "production", "network", ".id", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("id-42", nil)
			resolved, err := ExecuteDescribeComponentWithContext(params)
			require.NoError(t, err)
			require.Equal(t, "id-42", resolved.ComponentSection["vars"].(map[string]any)["id"])
		})
	}
}

func TestStarlarkMixedParents(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprint("conflict=", conflict), func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ATMOS_BASE_PATH", root)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			for _, dir := range []string{"stacks", "components/terraform/app", "components/terraform/network", "components/terraform/shared"} {
				require.NoError(t, os.MkdirAll(dir, 0o700))
			}
			require.NoError(t, os.WriteFile("atmos.yaml", []byte(`base_path: .
stacks:
  base_path: stacks
  included_paths: ["**/*.yaml", "**/*.atmos.star"]
components:
  terraform:
    base_path: components/terraform
`), 0o600))
			require.NoError(t, os.WriteFile("stacks/a.yaml", []byte(`name: prod
vars: {owner: platform}
components:
  terraform:
    network: {}
    shared:
      vars: {owner: common}
`), 0o600))
			owner := "common"
			if conflict {
				owner = "conflict"
			}
			require.NoError(t, os.WriteFile("stacks/b.atmos.star", []byte(fmt.Sprintf(`p = stack.new("prod", vars={"owner":"apps"})
component.new("app",stack=p)
component.new("shared",stack=p,vars={"owner":%q})
`, owner)), 0o600))
			config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
			require.NoError(t, err)
			data, err := ExportStack(t.Context(), &config, "prod", "yaml")
			if conflict {
				require.ErrorContains(t, err, "a.yaml")
				require.ErrorContains(t, err, "b.atmos.star")
				require.Empty(t, data)
				require.ErrorContains(t, ValidateStacks(&config), "shared")
				return
			}
			require.NoError(t, err)
			require.NoError(t, ValidateStacks(&config))
			require.Contains(t, string(data), "owner: apps")
			require.Contains(t, string(data), "owner: platform")
			for name, expected := range map[string][]string{"shared": {"a", "common"}, "network": {"a", "platform"}, "app": {"b", "apps"}} {
				result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{AtmosConfig: &config, Component: name, Stack: "prod"})
				require.NoError(t, err)
				require.Equal(t, expected[0], result.StackFile)
				require.Equal(t, expected[1], result.ComponentSection["vars"].(map[string]any)["owner"])
			}
		})
	}
}

func TestStackManifestFactoryOwners(t *testing.T) {
	root, err := filepath.Abs("testdata/starlark-cross-tool")
	require.NoError(t, err)
	t.Chdir(root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	t.Setenv("ATMOS_BASE_PATH", root)
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	original := stateGetter
	stateGetter = NewMockTerraformStateGetter(gomock.NewController(t))
	t.Cleanup(func() { stateGetter = original })
	require.NoError(t, ValidateStacks(&config))
	for _, tc := range []struct {
		entry, cidr, ami string
		replicas         int
	}{{"prod", "10.40.0.0/16", "ami-0123456789abcdef0", 4}, {"staging", "10.41.0.0/16", "ami-0fedcba9876543210", 2}} {
		name := "storefront-" + tc.entry
		for _, component := range []string{"web", "network", "worker-image", "cluster"} {
			result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{AtmosConfig: &config, Component: component, Stack: name})
			require.NoError(t, err)
			require.Equal(t, "deploy/"+tc.entry, filepath.ToSlash(result.StackFile))
			vars := result.ComponentSection["vars"].(map[string]any)
			switch component {
			case "network":
				require.Equal(t, tc.cidr, vars["cidr"])
			case "worker-image":
				require.Equal(t, "2026.12.1", vars["image_version"])
			case "cluster":
				require.Equal(t, tc.ami, vars["worker_ami_id"])
				require.Contains(t, fmt.Sprint(vars["subnet_ids"]), "network "+name+" .subnet_ids")
				require.Equal(t, map[string]any{"components": []any{map[string]any{"name": "network"}}}, result.ComponentSection["dependencies"])
			case "web":
				require.Equal(t, tc.replicas, vars["replicas"])
				require.Contains(t, fmt.Sprint(vars["cluster_name"]), "cluster "+name+" .cluster_name")
				require.Equal(t, map[string]any{"components": []any{map[string]any{"kind": "terraform", "name": "cluster"}}}, result.ComponentSection["dependencies"])
			}
		}
		for _, format := range []string{"yaml", "hcl"} {
			data, err := ExportStack(t.Context(), &config, name, format)
			require.NoError(t, err)
			require.Contains(t, string(data), "network "+name+" .subnet_ids")
			require.Contains(t, string(data), "cluster "+name+" .cluster_name")
			require.Contains(t, string(data), tc.ami)
		}
	}
}

func TestSharedExportResolvesComponentPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	writeIncidentFile(t, dir, "atmos.yaml", `base_path: .
stacks:
  base_path: stacks
  included_paths: ["**/*"]
components:
  terraform:
    base_path: components/terraform
`)
	writeIncidentFile(t, dir, "stacks/parent.yaml", `name: prod
vars: {owner: global, items: [global]}
settings: {tier: global}
components:
  terraform:
    base:
      metadata: {type: abstract}
      vars: {owner: inherited}
      settings: {tier: inherited}
    web:
      metadata: {inherits: [base]}
    legacy-base:
      metadata: {type: abstract}
      vars: {items: [base]}
    legacy:
      component: legacy-base
      vars: {items: [local]}
    other:
      settings: {list_merge_strategy: replace}
      vars: {items: [local]}
`)
	writeIncidentFile(t, dir, "stacks/sibling.atmos.star", `s=stack.new("prod")
component.new("api",stack=s)
component.new("app",stack=s,kind="custom",component="physical")`)
	for _, name := range []string{"api", "web", "other", "legacy-base"} {
		writeIncidentFile(t, dir, "components/terraform/"+name+"/main.tf", "")
	}
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	config.Settings.ListMergeStrategy = "append"
	for _, format := range []string{"yaml", "hcl"} {
		data, err := ExportStack(t.Context(), &config, "prod", format)
		require.NoError(t, err)
		path := "result.yaml"
		if format == "hcl" {
			path = "result.atmos.hcl"
		}
		writeIncidentFile(t, dir, path, string(data))
		result, err := ProcessYAMLConfigFileWithOptions(&config, dir, filepath.Join(dir, path), StackLoadOptions{})
		require.NoError(t, err)
		group := result.DeepMergedConfig["components"].(map[string]any)["terraform"].(map[string]any)
		web := group["web"].(map[string]any)
		require.Equal(t, "inherited", web["vars"].(map[string]any)["owner"])
		require.Equal(t, "inherited", web["settings"].(map[string]any)["tier"])
		require.Equal(t, []any{"local"}, group["other"].(map[string]any)["vars"].(map[string]any)["items"])
		processed, _, err := ProcessStackConfig(&config, dir, config.TerraformDirAbsolutePath, config.HelmfileDirAbsolutePath, config.PackerDirAbsolutePath, config.AnsibleDirAbsolutePath, path, result.DeepMergedConfig, false, false, "", map[string]map[string][]string{}, nil, true)
		require.NoError(t, err)
		legacy := processed["components"].(map[string]any)["terraform"].(map[string]any)["legacy"].(map[string]any)
		require.Equal(t, []any{"global", "base", "local"}, legacy["vars"].(map[string]any)["items"])
		require.Equal(t, "legacy-base", legacy["component"])
		app := processed["components"].(map[string]any)["custom"].(map[string]any)["app"].(map[string]any)
		require.Equal(t, "physical", app["metadata"].(map[string]any)["component"])
	}
}

func TestStarlarkExportRejectsInvalidParents(t *testing.T) {
	for _, tc := range []struct{ name, file, source, want string }{
		{"invalid entry", "broken.atmos.star", "stack.new('bad/name')", "invalid stack name"},
		{"duplicate key", "app.yaml", "name: prod", "share stack manifest key"},
		{"broken parent", "parent.yaml", "components: [", "parent.yaml"},
		{"missing import", "parent.atmos.hcl", `stack "prod" { import = ["absent.yaml"] }`, "absent.yaml"},
		{"implicit name", "parent.yaml", "vars: {stage: prod}\ncomponents: {terraform: {web: {}}}", "requires explicit parent names"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ATMOS_BASE_PATH", root)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			writeIncidentFile(t, root, "atmos.yaml", `base_path: .
stacks:
  base_path: stacks
  included_paths: ["**/*"]
  name_template: "{{.vars.stage}}"
components:
  terraform:
    base_path: components/terraform
`)
			writeIncidentFile(t, root, "stacks/app.atmos.star", `stack.new("prod")`)
			writeIncidentFile(t, root, "stacks/"+tc.file, tc.source)
			config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
			require.NoError(t, err)
			data, err := ExportStack(t.Context(), &config, "prod", "yaml")
			require.ErrorContains(t, err, tc.want)
			require.Empty(t, data)
		})
	}
}

func TestStarlarkSourceExportReload(t *testing.T) {
	const catalog = `def app(name):
    s = stack.new(name)
    uri = "git::file:///unavailable//site"
    opts = {"workdir": {"enabled": True}}
    net = component.new("network", stack=s, source={"uri": uri, "version": "v1"}, provision=opts)
    component.new("web", stack=s, source=uri + "?ref=v1", provision=opts, vars={"id": net.output("id")})
`
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("ATMOS_BASE_PATH", dir)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
			writeIncidentFile(t, dir, "atmos.yaml", `base_path: .
stacks:
  base_path: stacks
  included_paths: ["deploy/**/*"]
components:
  terraform:
    base_path: components/terraform
`)
			writeIncidentFile(t, dir, "stacks/catalog/apps.star", catalog)
			writeIncidentFile(t, dir, "stacks/deploy/dev.atmos.star", "apps = module.load(\"../catalog/apps.star\")\napps.app(\"dev\")")
			if shared {
				writeIncidentFile(t, dir, "stacks/deploy/extra.atmos.star", "s = stack.new('dev')\ncomponent.new('other',stack=s)")
			}
			config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
			require.NoError(t, err)
			check := func(t *testing.T, config *schema.AtmosConfiguration) {
				t.Helper()
				for name, spec := range map[string]map[string]any{
					"network": {"uri": "git::file:///unavailable//site", "version": "v1"},
					"web":     {"uri": "git::file:///unavailable//site?ref=v1"},
				} {
					result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{AtmosConfig: config, Component: name, Stack: "dev"})
					require.NoError(t, err)
					require.Equal(t, spec, result.ComponentSection["source"])
					require.Equal(t, map[string]any{"workdir": map[string]any{"enabled": true}}, result.ComponentSection["provision"])
					if name == "web" {
						require.Contains(t, fmt.Sprint(result.ComponentSection["vars"]), "network dev .id")
						require.Equal(t, map[string]any{"components": []any{map[string]any{"name": "network"}}}, result.ComponentSection["dependencies"])
					}
				}
			}
			check(t, &config)
			for format, file := range map[string]string{"yaml": "export.yaml", "hcl": "export.atmos.hcl"} {
				data, err := ExportStack(t.Context(), &config, "dev", format)
				require.NoError(t, err)
				writeIncidentFile(t, dir, "stacks/"+file, string(data))
				reloaded := config
				reloaded.StackConfigFilesAbsolutePaths = []string{filepath.Join(dir, "stacks", file)}
				check(t, &reloaded)
			}
			require.NoDirExists(t, filepath.Join(dir, ".workdir"))
			require.NoDirExists(t, filepath.Join(dir, "components"))
		})
	}
}

func TestMixedStarlarkExportBoundaries(t *testing.T) {
	for _, tc := range []struct {
		field, declaration string
		expected           map[string]any
		exportable         bool
	}{
		{"source", "source: ./src", map[string]any{"uri": "./src"}, true},
		{"provision", "provision: {workdir: {enabled: true}}", map[string]any{"workdir": map[string]any{"enabled": true}}, true},
		{"env", "env: {MODE: demo}", map[string]any{"MODE": "demo"}, false},
		{"backend", "backend: {local: {path: demo.tfstate}}\n      backend_type: local", map[string]any{"path": "demo.tfstate"}, false},
	} {
		t.Run(tc.field, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("ATMOS_BASE_PATH", root)
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			writeIncidentFile(t, root, "atmos.yaml", `base_path: .
stacks:
  base_path: stacks
  included_paths: ["deploy/**/*"]
components:
  terraform:
    base_path: components/terraform
`)
			writeIncidentFile(t, root, "stacks/deploy/worker.atmos.star", "s = stack.new('dev')\ncomponent.new('worker', stack=s)")
			writeIncidentFile(t, root, "stacks/deploy/api.yaml", "name: dev\ncomponents:\n  terraform:\n    api:\n      "+tc.declaration+"\n")
			config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
			require.NoError(t, err)
			describe := func(config *schema.AtmosConfiguration) {
				t.Helper()
				got, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{AtmosConfig: config, Component: "api", Stack: "dev"})
				require.NoError(t, err)
				require.Equal(t, tc.expected, got.ComponentSection[tc.field])
			}
			describe(&config)
			for format, file := range map[string]string{"yaml": "result.yaml", "hcl": "result.atmos.hcl"} {
				data, err := ExportStack(t.Context(), &config, "dev", format)
				if !tc.exportable {
					require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
					require.ErrorContains(t, err, "api.yaml: terraform/api:")
					require.ErrorContains(t, err, "unsupported shared component field "+tc.field)
					require.Empty(t, data)
					continue
				}
				require.NoError(t, err)
				writeIncidentFile(t, root, "stacks/"+file, string(data))
				reloaded := config
				reloaded.StackConfigFilesAbsolutePaths = []string{filepath.Join(root, "stacks", file)}
				describe(&reloaded)
			}
		})
	}
}

func TestSharedExportCustomSource(t *testing.T) {
	root := t.TempDir()
	writeIncidentFile(t, root, "app.atmos.star", `s = stack.new("dev")
component.new("app", stack=s, kind="custom", source="../library")`)
	writeIncidentFile(t, root, "other.atmos.star", `s = stack.new("dev")
component.new("other", stack=s, kind="custom", source={"uri": "../other"})`)
	config := schema.AtmosConfiguration{
		StacksBaseAbsolutePath:        root,
		StackConfigFilesAbsolutePaths: []string{filepath.Join(root, "app.atmos.star"), filepath.Join(root, "other.atmos.star")},
	}
	for _, format := range []string{"yaml", "hcl"} {
		data, err := ExportStack(t.Context(), &config, "dev", format)
		require.NoError(t, err)
		if format == "hcl" {
			data, err = manifest.Convert("dev.atmos.hcl", data, "yaml")
			require.NoError(t, err)
		}
		var result map[string]any
		require.NoError(t, yaml.Unmarshal(data, &result))
		group := result["components"].(map[string]any)["custom"].(map[string]any)
		require.Equal(t, "../library", group["app"].(map[string]any)["source"], format)
		require.Equal(t, map[string]any{"uri": "../other"}, group["other"].(map[string]any)["source"], format)
	}
}

func TestSharedNativeKeywordExport(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	writeIncidentFile(t, dir, "atmos.yaml", "base_path: .\nstacks:\n  base_path: stacks\n  included_paths: [\"deploy/**/*\"]\n")
	writeIncidentFile(t, dir, "stacks/deploy/other.yaml", "name: dev\ncomponents:\n  terraform:\n    sibling: {}\n")
	for kind, fields := range map[string]string{
		"ansible":            "",
		"aws/cloudformation": `, path="template.yaml", stack_name="dev-app"`,
		"helm":               `, chart=".", values={"label":"shop"}`,
		"kubernetes":         `, paths=["files"], manifests=[{"kind":"Namespace"}]`,
		"emulator":           `, driver="k3s"`,
		"container":          `, image="app:local", build={"context":"."}`,
	} {
		t.Run(kind, func(t *testing.T) {
			entry := fmt.Sprintf(`component.new("demo", stack=stack.new("dev"), kind=%q, source={"uri":"git::file:///unavailable", "version":"older"}, provision={"workdir":{"enabled":True}}%s)`, kind, fields)
			writeIncidentFile(t, dir, "stacks/deploy/dev.atmos.star", entry)
			config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
			require.NoError(t, err)
			authored, err := manifest.DecodeNative(t.Context(), "dev.atmos.star", entry, nil)
			require.NoError(t, err)
			want := authored[0].Config["components"].(map[string]any)[kind].(map[string]any)["demo"].(map[string]any)
			for _, format := range []string{"yaml", "hcl"} {
				t.Run(format, func(t *testing.T) {
					data, err := ExportStack(t.Context(), &config, "dev", format)
					require.NoError(t, err)
					var reloaded map[string]any
					if format == "hcl" {
						docs, err := manifest.DecodeHCL("export.atmos.hcl", string(data))
						require.NoError(t, err)
						reloaded = docs[0].Config
					} else {
						require.NoError(t, yaml.Unmarshal(data, &reloaded))
					}
					groups := reloaded["components"].(map[string]any)
					require.Contains(t, groups["terraform"], "sibling")
					got := groups[kind].(map[string]any)["demo"].(map[string]any)
					require.Subset(t, got, want)
				})
			}
		})
	}
	require.NoDirExists(t, filepath.Join(dir, ".workdir"))
}

// Package sourcetest provides fixtures for tests that check that public Go APIs never
// return the YAML function source transport (see pkg/function/yamlsource).
package sourcetest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	dirPermissions  = 0o755
	filePermissions = 0o600
)

// StackManifest is a stack manifest whose component vars use explicit YAML function tags
// with and without an argument, and one authored string that only looks like a function.
const StackManifest = `vars:
  stage: dev
components:
  terraform:
    app:
      vars:
        vpc_id: !terraform.output vpc vpc_id
        region: !env AWS_REGION
        name: !template "app-name"
        root: !repo-root
        quoted: "!env QUOTED"
`

// Expected maps each var to the value a public API must return for it when YAML functions
// are not evaluated: a yamlsource.Unevaluated value for each function, and the authored string
// for "quoted", which only looks like a function. !repo-root is omitted: depending on the
// phase it can resolve while loading.
var Expected = map[string]any{
	"vpc_id": yamlsource.Unevaluated{Tag: "!terraform.output", Arg: "vpc vpc_id"},
	"region": yamlsource.Unevaluated{Tag: "!env", Arg: "AWS_REGION"},
	"name":   yamlsource.Unevaluated{Tag: "!template", Arg: "app-name"},
	"quoted": "!env QUOTED",
}

// Project is a minimal Atmos project in a temporary directory.
type Project struct {
	// Dir is the project root; atmos.yaml uses it as base_path.
	Dir string
	// StacksDir is the absolute stacks directory.
	StacksDir string
	// ComponentsDir is the absolute Terraform components directory.
	ComponentsDir string
	// StackFile is the absolute path of the only stack manifest, dev.yaml.
	StackFile string
}

// WriteProject writes a project with one stack ("dev") and one Terraform component ("app").
func WriteProject(t *testing.T) Project {
	defer perf.Track(nil, "sourcetest.WriteProject")()

	t.Helper()
	dir := t.TempDir()
	project := Project{
		Dir:           dir,
		StacksDir:     filepath.Join(dir, "stacks"),
		ComponentsDir: filepath.Join(dir, "components", "terraform"),
		StackFile:     filepath.Join(dir, "stacks", "dev.yaml"),
	}
	app := filepath.Join(project.ComponentsDir, "app")
	require.NoError(t, os.MkdirAll(app, dirPermissions))
	require.NoError(t, os.MkdirAll(project.StacksDir, dirPermissions))
	variables := "variable \"vpc_id\" {}\nvariable \"region\" {}\nvariable \"name\" {}\nvariable \"root\" {}\nvariable \"quoted\" {}\nvariable \"stage\" {}\n"
	require.NoError(t, os.WriteFile(filepath.Join(app, "main.tf"), []byte(variables), filePermissions))
	require.NoError(t, os.WriteFile(project.StackFile, []byte(StackManifest), filePermissions))
	// Encode the path as a YAML string, so any character in the temporary directory survives.
	basePath, err := yaml.Marshal(map[string]string{"base_path": filepath.ToSlash(dir)})
	require.NoError(t, err)
	atmosYAML := string(basePath) + `components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: ["**/*"]
  name_pattern: "{stage}"
logs:
  level: Warning
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(atmosYAML), filePermissions))
	return project
}

// RequireNoTransport fails when value, serialized to YAML, still contains the internal source
// transport or its encoded metadata. It does not look for the project path, which whole
// documents such as describe output legitimately contain (atmos_cli_config.base_path); check the
// parts that must not contain it with RequireNoProjectPath.
func RequireNoTransport(t *testing.T, value any) {
	defer perf.Track(nil, "sourcetest.RequireNoTransport")()

	t.Helper()
	RequireNoTransportText(t, serialize(t, value))
}

// RequireNoTransportText is RequireNoTransport for text that is already serialized.
func RequireNoTransportText(t *testing.T, text string) {
	defer perf.Track(nil, "sourcetest.RequireNoTransportText")()

	t.Helper()
	require.NotContains(t, text, "atmos-yaml-source", "public results must not contain the internal source transport")
	require.NotContains(t, text, "eyJ0YWciOi", "public results must not contain encoded source metadata")
}

// RequireNoProjectPath fails when value, serialized to YAML, contains the absolute path of the
// project, which a leaked source transport would carry. Use it on values that never hold paths,
// such as the vars of the test component.
func RequireNoProjectPath(t *testing.T, value any, project Project) {
	defer perf.Track(nil, "sourcetest.RequireNoProjectPath")()

	t.Helper()
	RequireNoProjectPathText(t, serialize(t, value), project)
}

// RequireNoProjectPathText is RequireNoProjectPath for YAML text that is already serialized, such
// as the documents the stack processor returns. It checks the decoded scalars as well as the raw
// text, because a quoted scalar can escape the path (a Windows `C:\\work` decodes to `C:\work`).
func RequireNoProjectPathText(t *testing.T, text string, project Project) {
	defer perf.Track(nil, "sourcetest.RequireNoProjectPathText")()

	t.Helper()
	require.NotEmpty(t, project.Dir, "the project must have a directory")
	leaked, err := leaksPath(text, project.Dir)
	require.NoError(t, err, "the value must be YAML")
	require.False(t, leaked, "the value must not contain the project path %q", project.Dir)
}

// leaksPath reports whether the YAML text holds dir, natively or slash-normalized, either in the
// text itself or in a decoded scalar.
func leaksPath(text, dir string) (bool, error) {
	forms := []string{dir, filepath.ToSlash(dir)}
	if containsAny(text, forms) {
		return true, nil
	}
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(text), &document); err != nil {
		return false, fmt.Errorf("%w: %w", errUtils.ErrParseYAML, err)
	}
	return scalarContains(&document, forms), nil
}

func scalarContains(node *yaml.Node, forms []string) bool {
	if node.Kind == yaml.ScalarNode && containsAny(node.Value, forms) {
		return true
	}
	for _, child := range node.Content {
		if scalarContains(child, forms) {
			return true
		}
	}
	return false
}

func containsAny(text string, forms []string) bool {
	for _, form := range forms {
		if strings.Contains(text, form) {
			return true
		}
	}
	return false
}

func serialize(t *testing.T, value any) string {
	t.Helper()
	out, err := yaml.Marshal(value)
	require.NoError(t, err)
	return string(out)
}

// RequireExpectedVars checks the vars that hold unevaluated functions.
func RequireExpectedVars(t *testing.T, vars map[string]any) {
	defer perf.Track(nil, "sourcetest.RequireExpectedVars")()

	t.Helper()
	require.NotNil(t, vars, "the component must have vars")
	for name, want := range Expected {
		require.Equal(t, want, vars[name], "var %q", name)
	}
}

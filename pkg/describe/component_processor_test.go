package describe

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	u "github.com/cloudposse/atmos/pkg/utils"
)

func logOnFailure(t *testing.T, result map[string]any) {
	t.Helper()
	resultYaml, _ := u.ConvertToYAML(result)
	t.Cleanup(func() {
		if t.Failed() {
			if resultYaml != "" {
				t.Logf("Component section:\n%s", resultYaml)
			} else {
				t.Logf("Component section (raw): %+v", result)
			}
		}
	})
}

func TestProcessComponentInStack(t *testing.T) {
	t.Parallel()

	component := "infra/vpc"
	stack := "tenant1-ue2-dev"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)
	logOnFailure(t, result)
}

func TestProcessComponentInStackReturnsVars(t *testing.T) {
	t.Parallel()

	component := "top-level-component1"
	stack := "tenant1-ue2-dev"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "tenant1", vars["tenant"])
	assert.Equal(t, "ue2", vars["environment"])
	assert.Equal(t, "dev", vars["stage"])
}

func TestProcessComponentInStackReturnsWorkspace(t *testing.T) {
	t.Parallel()

	component := "test/test-component-override-3"
	stack := "tenant1-ue2-dev"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)

	workspace, ok := result["workspace"].(string)
	require.True(t, ok, "result should contain 'workspace'")
	assert.NotEmpty(t, workspace)
}

func TestProcessComponentInStackErrorCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		component string
		stack     string
	}{
		{"invalid component", "nonexistent-component", "tenant1-ue2-dev"},
		{"invalid stack", "infra/vpc", "nonexistent-stack"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ProcessComponentInStack(tt.component, tt.stack, "", "")
			assert.Error(t, err)
		})
	}
}

func TestProcessComponentFromContext(t *testing.T) {
	t.Parallel()

	result, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:   "infra/vpc",
		Tenant:      "tenant1",
		Environment: "ue2",
		Stage:       "dev",
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	logOnFailure(t, result)
}

func TestProcessComponentFromContextReturnsVars(t *testing.T) {
	t.Parallel()

	result, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:   "top-level-component1",
		Tenant:      "tenant1",
		Environment: "ue2",
		Stage:       "dev",
	})
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "tenant1", vars["tenant"])
	assert.Equal(t, "ue2", vars["environment"])
	assert.Equal(t, "dev", vars["stage"])
}

func TestProcessComponentFromContextNilParams(t *testing.T) {
	t.Parallel()

	_, err := ProcessComponentFromContext(nil)
	assert.Error(t, err)
}

func TestProcessComponentFromContextErrorCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		params *ComponentFromContextParams
	}{
		{
			"invalid component",
			&ComponentFromContextParams{
				Component:   "nonexistent-component",
				Tenant:      "tenant1",
				Environment: "ue2",
				Stage:       "dev",
			},
		},
		{
			"invalid context",
			&ComponentFromContextParams{
				Component:   "infra/vpc",
				Tenant:      "nonexistent",
				Environment: "xxx",
				Stage:       "yyy",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ProcessComponentFromContext(tt.params)
			assert.Error(t, err)
		})
	}
}

func TestProcessComponentInStackMatchesFromContext(t *testing.T) {
	t.Parallel()

	component := "infra/vpc"
	stack := "tenant1-ue2-dev"

	resultByStack, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)

	resultByContext, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:   component,
		Tenant:      "tenant1",
		Environment: "ue2",
		Stage:       "dev",
	})
	require.NoError(t, err)

	resultByStackYaml, err := u.ConvertToYAML(resultByStack)
	require.NoError(t, err)
	resultByContextYaml, err := u.ConvertToYAML(resultByContext)
	require.NoError(t, err)

	assert.Equal(t, resultByStackYaml, resultByContextYaml,
		"ProcessComponentInStack and ProcessComponentFromContext should return the same result")
}

func TestProcessComponentInStackTenant2(t *testing.T) {
	t.Parallel()

	component := "infra/vpc"
	stack := "tenant2-ue2-dev"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "tenant2", vars["tenant"])
	assert.Equal(t, "ue2", vars["environment"])
	assert.Equal(t, "dev", vars["stage"])
}

func TestProcessComponentFromContextTenant2(t *testing.T) {
	t.Parallel()

	result, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:   "infra/vpc",
		Tenant:      "tenant2",
		Environment: "ue2",
		Stage:       "dev",
	})
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "tenant2", vars["tenant"])
}

func TestProcessComponentInStackDerivedComponent(t *testing.T) {
	t.Parallel()

	component := "derived-component-3"
	stack := "tenant1-ue2-test-1"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)
	logOnFailure(t, result)
}

func TestProcessComponentInStackServiceIamRole(t *testing.T) {
	t.Parallel()

	component := "service-iam-role/webservices/prod"
	stack := "tenant2-ue2-prod"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)
	logOnFailure(t, result)
}

// Tests using the locals-logical-names fixture which uses stacks.name_template
// instead of stacks.name_pattern. This exercises the stackNameTemplate branch
// in ProcessComponentFromContext.

func TestProcessComponentInStackWithNameTemplate(t *testing.T) {
	t.Parallel()

	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "locals-logical-names")
	component := "vpc"
	stack := "dev-us-east-1"

	result, err := ProcessComponentInStack(component, stack, atmosCliConfigPath, "")
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "dev", vars["environment"])
	assert.Equal(t, "us-east-1", vars["stage"])
}

func TestProcessComponentFromContextWithNameTemplate(t *testing.T) {
	t.Parallel()

	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "locals-logical-names")

	result, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:          "vpc",
		Environment:        "dev",
		Stage:              "us-east-1",
		AtmosCliConfigPath: atmosCliConfigPath,
	})
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "dev", vars["environment"])
	assert.Equal(t, "us-east-1", vars["stage"])
}

func TestProcessComponentFromContextWithNameTemplateInvalidContext(t *testing.T) {
	t.Parallel()

	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "locals-logical-names")

	_, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:          "vpc",
		Environment:        "nonexistent",
		Stage:              "xxx",
		AtmosCliConfigPath: atmosCliConfigPath,
	})
	assert.Error(t, err)
}

func TestProcessComponentFromContextMatchesStackWithNameTemplate(t *testing.T) {
	t.Parallel()

	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "locals-logical-names")

	resultByStack, err := ProcessComponentInStack("vpc", "prod-us-west-2", atmosCliConfigPath, "")
	require.NoError(t, err)

	resultByContext, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:          "vpc",
		Environment:        "prod",
		Stage:              "us-west-2",
		AtmosCliConfigPath: atmosCliConfigPath,
	})
	require.NoError(t, err)

	resultByStackYaml, err := u.ConvertToYAML(resultByStack)
	require.NoError(t, err)
	resultByContextYaml, err := u.ConvertToYAML(resultByContext)
	require.NoError(t, err)

	assert.Equal(t, resultByStackYaml, resultByContextYaml,
		"ProcessComponentInStack and ProcessComponentFromContext should return the same result with name_template")
}

// Tests for WithProcessTemplates and WithProcessYamlFunctions functional options.
// Each flag is tested independently against fixtures that contain templates and YAML functions,
// verifying that disabling one flag does not affect the other.

func TestProcessComponentInStackTemplatesDisabledOnly(t *testing.T) {
	t.Parallel()

	// Uses stack-templates fixture where component-1 has Go templates in vars:
	//   foo: "{{ .settings.config.a }}"  → resolves to "component-1-a" when templates enabled
	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "stack-templates")

	result, err := ProcessComponentInStack(
		"component-1", "nonprod", atmosCliConfigPath, "",
		WithProcessTemplates(false),
		WithProcessYamlFunctions(true),
	)
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")

	// With templates disabled, vars should contain the raw Go template strings
	assert.Equal(t, "{{ .settings.config.a }}", vars["foo"],
		"with WithProcessTemplates(false), Go template should NOT be resolved")
	assert.Equal(t, "{{ .settings.config.b }}", vars["bar"],
		"with WithProcessTemplates(false), Go template should NOT be resolved")
}

func TestProcessComponentInStackTemplatesEnabledOnly(t *testing.T) {
	t.Parallel()

	// Same fixture, but with templates enabled — verifies the templates are actually resolved
	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "stack-templates")

	result, err := ProcessComponentInStack(
		"component-1", "nonprod", atmosCliConfigPath, "",
		WithProcessTemplates(true),
		WithProcessYamlFunctions(false),
	)
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")

	// With templates enabled, vars should contain the resolved values
	assert.Equal(t, "component-1-a", vars["foo"],
		"with WithProcessTemplates(true), Go template should be resolved")
	assert.Equal(t, "component-1-b", vars["bar"],
		"with WithProcessTemplates(true), Go template should be resolved")
}

func TestProcessComponentInStackYamlFunctionsDisabledOnly(t *testing.T) {
	t.Parallel()

	// Uses atmos-template-yaml-function fixture where test-basic-template has !template YAML tags:
	//   simple_string: !template "hello-world"
	//   json_number: !template '42'
	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "atmos-template-yaml-function")

	result, err := ProcessComponentInStack(
		"test-basic-template", "nonprod", atmosCliConfigPath, "",
		WithProcessTemplates(true),
		WithProcessYamlFunctions(false),
	)
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")

	// With YAML functions disabled, !template tags should NOT be resolved —
	// the raw tag + value should be preserved as an unevaluated function.
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!template", Arg: "hello-world"}, vars["simple_string"],
		"with WithProcessYamlFunctions(false), !template should NOT decode the value")
	// json_number: !template '42' — when not processed, should remain as the unevaluated "!template 42"
	assert.Equal(t, yamlsource.Unevaluated{Tag: "!template", Arg: "42"}, vars["json_number"],
		"with WithProcessYamlFunctions(false), !template '42' should remain unevaluated")
}

func TestProcessComponentInStackYamlFunctionsEnabledOnly(t *testing.T) {
	t.Parallel()

	// Same fixture, but with YAML functions enabled — verifies they are actually resolved
	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "atmos-template-yaml-function")

	result, err := ProcessComponentInStack(
		"test-basic-template", "nonprod", atmosCliConfigPath, "",
		WithProcessTemplates(false),
		WithProcessYamlFunctions(true),
	)
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")

	// With YAML functions enabled, !template tags should decode JSON values
	// json_number: !template '42' → should be decoded to numeric 42
	jsonNumber, numberOk := vars["json_number"]
	require.True(t, numberOk, "result vars should contain 'json_number'")
	assert.NotEqual(t, "42", jsonNumber,
		"with WithProcessYamlFunctions(true), !template '42' should be decoded from JSON string to number")
}

func TestProcessComponentInStackBackwardCompatNoOptions(t *testing.T) {
	t.Parallel()

	// Verify that calling without any options (the old 4-arg signature) still works
	component := "infra/vpc"
	stack := "tenant1-ue2-dev"

	result, err := ProcessComponentInStack(component, stack, "", "")
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")
	assert.Equal(t, "tenant1", vars["tenant"])
}

func TestProcessComponentFromContextWithProcessingDisabled(t *testing.T) {
	t.Parallel()

	// Uses stack-templates fixture (name_template: "{{ .vars.stage }}")
	// Verifies that ProcessComponentFromContext also respects the functional options
	atmosCliConfigPath := filepath.Join("..", "..", "tests", "fixtures", "scenarios", "stack-templates")

	result, err := ProcessComponentFromContext(
		&ComponentFromContextParams{
			Component:          "component-1",
			Stage:              "nonprod",
			AtmosCliConfigPath: atmosCliConfigPath,
		},
		WithProcessTemplates(false),
		WithProcessYamlFunctions(false),
	)
	require.NoError(t, err)
	require.NotNil(t, result)

	vars, ok := result["vars"].(map[string]any)
	require.True(t, ok, "result should contain 'vars' section")

	// With templates disabled, vars should contain raw Go template strings
	assert.Equal(t, "{{ .settings.config.a }}", vars["foo"],
		"ProcessComponentFromContext should respect WithProcessTemplates(false)")
}

func TestProcessComponentFromContextNoNameConfig(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	atmosYaml := []byte(`base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"
`)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), atmosYaml, 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "stacks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(tmpDir, "components", "terraform"), 0o755))

	_, err := ProcessComponentFromContext(&ComponentFromContextParams{
		Component:          "test",
		Environment:        "dev",
		Stage:              "us-east-1",
		AtmosCliConfigPath: tmpDir,
		AtmosBasePath:      tmpDir,
	})
	assert.Error(t, err)
}

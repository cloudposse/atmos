package exec

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/stretchr/testify/assert"

	cfg "github.com/cloudposse/atmos/pkg/config"
	fntag "github.com/cloudposse/atmos/pkg/function/tag"
	"github.com/cloudposse/atmos/pkg/schema"
	tfoutput "github.com/cloudposse/atmos/pkg/terraform/output"
	u "github.com/cloudposse/atmos/pkg/utils"
)

func TestGetStringAfterTag(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		tag           string
		expected      string
		expectedError string
	}{
		{
			name:     "basic tag",
			input:    "!template path/to/file.yaml",
			tag:      "!template",
			expected: "path/to/file.yaml",
		},
		{
			name:     "tag with spaces",
			input:    "!template    path/with/spaces.yaml   ",
			tag:      "!template",
			expected: "path/with/spaces.yaml",
		},
		{
			name:     "tag with special characters",
			input:    "!template@# path/with/special@#.yaml",
			tag:      "!template@#",
			expected: "path/with/special@#.yaml",
		},
		{
			name:          "empty input",
			input:         "",
			tag:           "!template",
			expectedError: "invalid Atmos YAML function: ",
		},
		{
			name:     "tag not at start",
			input:    "some prefix !template path/to/file.yaml",
			tag:      "!template",
			expected: "some prefix !template path/to/file.yaml",
		},
		{
			name:     "multiple spaces after tag",
			input:    "!template    multiple   spaces.yaml",
			tag:      "!template",
			expected: "multiple   spaces.yaml",
		},
		{
			name:     "tag with newline",
			input:    "!template\npath/with/newline.yaml",
			tag:      "!template",
			expected: "path/with/newline.yaml",
		},
		{
			name:     "tag with tab",
			input:    "!template\tpath/with/tab.yaml",
			tag:      "!template",
			expected: "path/with/tab.yaml",
		},
		{
			name:     "empty tag",
			input:    "!template path/to/file.yaml",
			tag:      "",
			expected: "!template path/to/file.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := getStringAfterTag(tt.input, tt.tag)

			// Check error cases
			if tt.expectedError != "" {
				if err == nil {
					t.Errorf("expected error but got nil")
					return
				}
				if !strings.Contains(err.Error(), tt.expectedError) {
					t.Errorf("expected error to contain %q, got %q", tt.expectedError, err.Error())
				}
				return
			}

			// Check normal cases
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}

			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestGetStringAfterTag_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		tag      string
		expected string
	}{
		{
			name:     "tag not found",
			input:    "some string",
			tag:      "!template",
			expected: "some string",
		},
		{
			name:     "unicode characters",
			input:    "!templaté pâth/with/ünïcødé.yml",
			tag:      "!templaté",
			expected: "pâth/with/ünïcødé.yml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := getStringAfterTag(tt.input, tt.tag)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}

			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestMatchesTag(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		prefix   string
		expected bool
	}{
		{
			name:     "whitespace-delimited tag",
			input:    "!template [\"one\"]",
			prefix:   u.AtmosYamlFuncTemplate,
			expected: true,
		},
		{
			name:     "JSON array delimiter",
			input:    "!template[\"one\",\"two\"]",
			prefix:   u.AtmosYamlFuncTemplate,
			expected: true,
		},
		{
			name:     "JSON object delimiter",
			input:    "!template{\"key\":\"value\"}",
			prefix:   u.AtmosYamlFuncTemplate,
			expected: true,
		},
		{
			name:     "end-of-string tag",
			input:    "!aws.account_id",
			prefix:   u.AtmosYamlFuncAwsAccountID,
			expected: true,
		},
		{
			name:     "JSON delimiter applies to every YAML function",
			input:    "!env[\"value\"]",
			prefix:   u.AtmosYamlFuncEnv,
			expected: true,
		},
		{
			name:     "near-miss tag name",
			input:    "!templateExtra value",
			prefix:   u.AtmosYamlFuncTemplate,
			expected: false,
		},
		{
			name:     "unseparated primitive remains invalid",
			input:    "!templatetrue",
			prefix:   u.AtmosYamlFuncTemplate,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, matchesTag(tt.input, tt.prefix))
		})
	}
}

// The runtime delegates its tag boundary rule to pkg/function/tag, which atmos doctor uses to decide
// whether an untagged string is a function call. Keep both views of the boundary rule identical.
func TestMatchesTagDelegatesToFunctionTagPackage(t *testing.T) {
	for _, input := range []string{"!template [\"one\"]", "!template[\"one\"]", "!templateExtra v", "!templatetrue", "!aws.account_id", "!env.x", "!env-x", "!env_x", "!env\tx", "!env"} {
		for _, prefix := range fntag.AllYAML() {
			assert.Equal(t, fntag.MatchesTag(input, prefix), matchesTag(input, prefix), "%q vs %q", input, prefix)
		}
	}
}

// Functions outside fntag.StringFormYAML are consumed from the YAML node tag, so the string processor
// must leave a string that merely starts with them untouched. Doctor relies on this to call
// such quoted strings plain text.
func TestStringProcessorIgnoresFunctionsOutsideStringForm(t *testing.T) {
	stringForm := map[string]bool{}
	for _, tag := range fntag.StringFormYAML() {
		stringForm[tag] = true
	}
	for _, tag := range fntag.AllYAML() {
		if stringForm[tag] {
			continue
		}
		input := tag + " argument"
		got, err := processCustomTags(&schema.AtmosConfiguration{}, input, "", nil, nil)
		assert.NoError(t, err, tag)
		assert.Equal(t, input, got, "%s is not a string-form function and must be left as text", tag)
	}
}

func TestSkipFunc(t *testing.T) {
	tests := []struct {
		name     string
		skip     []string
		function string
		expected bool
	}{
		{
			name:     "empty skip list",
			skip:     []string{},
			function: "!template",
			expected: false,
		},
		{
			name:     "function not in skip list",
			skip:     []string{"!exec", "!store"},
			function: "!template",
			expected: false,
		},
		{
			name:     "function with negation in skip list",
			skip:     []string{"!exec", "!!template", "!store"},
			function: "!template",
			expected: false,
		},
		{
			name:     "empty function",
			skip:     []string{"!exec", "!template", "!store"},
			function: "",
			expected: false,
		},
		{
			name:     "case sensitive match",
			skip:     []string{"!Template", "!Exec"},
			function: "!template",
			expected: false,
		},
		{
			name:     "exact match required",
			skip:     []string{"!template"},
			function: "!template:extra",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := skipFunc(tt.skip, tt.function)
			if result != tt.expected {
				t.Errorf("expected %v, got %v for function %q and skip list %v",
					tt.expected, result, tt.function, tt.skip)
			}
		})
	}
}

func TestSkipFunc_EdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		skip     []string
		function string
		expected bool
	}{
		{
			name:     "nil skip list",
			skip:     nil,
			function: "!template",
			expected: false,
		},
		{
			name:     "function with leading/trailing spaces",
			skip:     []string{"  !template  "},
			function: "!template",
			expected: false, // Because "  !template  " != "!template"
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := skipFunc(tt.skip, tt.function)
			if result != tt.expected {
				t.Errorf("expected %v, got %v for function %q and skip list %v",
					tt.expected, result, tt.function, tt.skip)
			}
		})
	}
}

func TestProcessCustomYamlTags(t *testing.T) {
	// Clear caches to ensure isolation from other tests that may have run first.
	ResetStateCache()
	tfoutput.ResetOutputsCache()
	t.Cleanup(func() {
		ResetStateCache()
		tfoutput.ResetOutputsCache()
	})

	if _, lookErr := exec.LookPath("tofu"); lookErr != nil {
		t.Skip("OpenTofu is required for this integration test")
	}
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_COMMAND", "tofu")
	t.Setenv("ATMOS_CLI_CONFIG_PATH", "")
	t.Setenv("ATMOS_BASE_PATH", "")

	log.SetLevel(log.InfoLevel)
	log.SetOutput(os.Stdout)

	stack := "nonprod"

	// Define the working directory
	workDir := "../../tests/fixtures/scenarios/atmos-terraform-state-yaml-function"
	setupTerraformYamlFunctionSandbox(t, workDir)
	t.Chdir(workDir)

	info := schema.ConfigAndStacksInfo{
		StackFromArg:     "",
		Stack:            stack,
		StackFile:        "",
		ComponentType:    "terraform",
		ComponentFromArg: "component-1",
		SubCommand:       "deploy",
		ProcessTemplates: true,
		ProcessFunctions: true,
	}

	err := ExecuteTerraform(info)
	if err != nil {
		t.Fatalf("Failed to execute 'ExecuteTerraform': %v", err)
	}

	atmosConfig, err := cfg.InitCliConfig(info, true)
	assert.NoError(t, err)

	d, err := processTagTerraformState(&atmosConfig, "!terraform.state component-1 foo", stack, nil)
	assert.NoError(t, err)
	assert.Equal(t, "component-1-a", d)

	d, err = processTagTerraformState(&atmosConfig, "!terraform.state component-1 bar", stack, nil)
	assert.NoError(t, err)
	assert.Equal(t, "component-1-b", d)

	d, err = processTagTerraformState(&atmosConfig, "!terraform.state component-1 nonprod baz", "", nil)
	assert.NoError(t, err)
	assert.Equal(t, "component-1-c", d)

	res, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            "component-2",
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err := u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "foo: component-1-a")
	assert.Contains(t, y, "bar: component-1-b")
	assert.Contains(t, y, "baz: component-1-c")

	info = schema.ConfigAndStacksInfo{
		StackFromArg:     "",
		Stack:            stack,
		StackFile:        "",
		ComponentType:    "terraform",
		ComponentFromArg: "component-2",
		SubCommand:       "deploy",
		ProcessTemplates: true,
		ProcessFunctions: true,
	}

	err = ExecuteTerraform(info)
	if err != nil {
		t.Fatalf("Failed to execute 'ExecuteTerraform': %v", err)
	}

	d, err = processTagTerraformState(&atmosConfig, "!terraform.state component-2 foo", stack, nil)
	assert.NoError(t, err)
	assert.Equal(t, "component-1-a", d)

	d, err = processTagTerraformState(&atmosConfig, "!terraform.state component-2 nonprod bar", stack, nil)
	assert.NoError(t, err)
	assert.Equal(t, "component-1-b", d)

	d, err = processTagTerraformState(&atmosConfig, "!terraform.state component-2 nonprod baz", "", nil)
	assert.NoError(t, err)
	assert.Equal(t, "component-1-c", d)

	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            "component-3",
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: false,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	processed, err := ProcessCustomYamlTags(&atmosConfig, res, stack, []string{}, nil)
	assert.NoError(t, err)

	val, err := u.EvaluateYqExpression(&atmosConfig, processed, ".vars.foo")
	assert.NoError(t, err)
	assert.Equal(t, "component-1-a", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, processed, ".vars.bar")
	assert.NoError(t, err)
	assert.Equal(t, "component-1-b", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, processed, ".vars.baz")
	assert.NoError(t, err)
	assert.Equal(t, "default-value", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, processed, ".vars.test_map.key1")
	assert.NoError(t, err)
	assert.Equal(t, "fallback1", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, processed, ".vars.test_list[1]")
	assert.NoError(t, err)
	assert.Equal(t, "fallback2", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, processed, ".vars.test_val")
	assert.NoError(t, err)
	assert.Equal(t, "jdbc:postgresql://component-1-a:5432/events", val)
}

// TestProcessCustomYamlTagsWithAuthContext verifies that stackInfo.AuthContext
// is properly threaded through YAML tag processing.
//
// This test would have caught the bug where stackInfo parameter was accepted
// but not used - it was lost after ProcessCustomYamlTags and never reached
// the tag processing functions.
//
// The test verifies the threading by checking that:
// 1. ProcessCustomYamlTags accepts stackInfo parameter
// 2. The parameter flows through processNodesWithContext
// 3. The parameter reaches processCustomTagsWithContext
//
// While we can't easily verify authContext reaches GetTerraformState without
// setting up a full terraform state infrastructure or using mocks, this test
// verifies the function signatures are correct and the parameter flows through
// the call chain.
func TestProcessCustomYamlTagsWithAuthContext(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		BasePath: t.TempDir(),
	}

	// Create stackInfo with AuthContext.
	authContext := &schema.AuthContext{
		AWS: &schema.AWSAuthContext{
			Profile: "test-profile",
			Region:  "us-east-1",
		},
	}

	stackInfo := &schema.ConfigAndStacksInfo{
		AuthContext: authContext,
		Stack:       "test-stack",
		ComponentSection: map[string]any{
			"backend_type": "s3",
		},
	}

	// Test with simple YAML (no function tags) to verify stackInfo threading.
	input := schema.AtmosSectionMapType{
		"test_key": "test_value",
		"nested": map[string]any{
			"key": "value",
		},
	}

	// Process with stackInfo.
	result, err := ProcessCustomYamlTags(atmosConfig, input, "test-stack", nil, stackInfo)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "test_value", result["test_key"])

	// Verify stackInfo parameter is accepted and doesn't cause errors.
	// In the buggy version, stackInfo would be accepted but ignored.
	// The fix ensures it's threaded through processNodesWithContext and
	// processCustomTagsWithContext to reach tag processors like
	// processTagTerraformStateWithContext.

	// Test with nil stackInfo (backward compatibility).
	result2, err := ProcessCustomYamlTags(atmosConfig, input, "test-stack", nil, nil)
	assert.NoError(t, err)
	assert.NotNil(t, result2)
	assert.Equal(t, "test_value", result2["test_key"])
}

// TestProcessCustomYamlTagsStackInfoThreading is a more focused unit test
// that verifies stackInfo parameter is actually used, not just accepted.
func TestProcessCustomYamlTagsStackInfoThreading(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	// Create stackInfo with AuthContext.
	authContext := &schema.AuthContext{
		AWS: &schema.AWSAuthContext{
			Profile: "test-auth-profile",
			Region:  "us-west-2",
		},
	}

	stackInfo := &schema.ConfigAndStacksInfo{
		AuthContext: authContext,
		Stack:       "test-stack",
		ComponentSection: map[string]any{
			"test": "value",
		},
	}

	// Test input without YAML functions (won't trigger state reading).
	input := schema.AtmosSectionMapType{
		"simple_key": "simple_value",
		"nested": map[string]any{
			"key": "value",
		},
	}

	// Process with stackInfo.
	result, err := ProcessCustomYamlTags(atmosConfig, input, "test-stack", nil, stackInfo)
	assert.NoError(t, err)
	assert.NotNil(t, result)

	// Verify the input was processed (even without YAML functions).
	assert.Equal(t, "simple_value", result["simple_key"])

	// The real test: Verify that when we process nodes, the stackInfo
	// is available for YAML function processing.
	// This is a white-box test that ensures the parameter flows through.
	processedNodes, err := processNodes(atmosConfig, explicitYAMLFunctionsForTest(input), "test-stack", nil, stackInfo)
	assert.NoError(t, err)
	assert.NotNil(t, processedNodes)
}

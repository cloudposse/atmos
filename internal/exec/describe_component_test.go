package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/schema"
	storepkg "github.com/cloudposse/atmos/pkg/store"
	u "github.com/cloudposse/atmos/pkg/utils"
)

func TestInjectDescribeComponentStoreAuthResolver_ResolverOnly(t *testing.T) {
	ctrl := gomock.NewController(t)
	authManager := authtypes.NewMockAuthManager(ctrl)
	mockStore := storepkg.NewMockIdentityAwareStore(ctrl)

	authManager.EXPECT().GetStackInfo().Return(&schema.ConfigAndStacksInfo{})
	mockStore.EXPECT().
		SetAuthContext(gomock.Not(nil), "").
		Do(func(resolver storepkg.AuthContextResolver, identityName string) {
			assert.NotNil(t, resolver)
			assert.Empty(t, identityName)
		})

	atmosConfig := &schema.AtmosConfiguration{
		Stores: storepkg.StoreRegistry{
			"explicit-identity-store": mockStore,
		},
	}

	injectDescribeComponentStoreAuthResolver(atmosConfig, authManager)
}

func TestExecuteDescribeComponentCmd_Success_YAMLWithPager(t *testing.T) {
	// Set up gomock controller
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockedExec := &DescribeComponentExec{
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format string, file string, data any) error {
			return nil
		},
		IsTTYSupportForStdout: func() bool {
			return true
		},
		executeDescribeComponent: func(params *ExecuteDescribeComponentParams) (map[string]any, error) {
			return map[string]any{
				"component": params.Component,
				"stack":     params.Stack,
			}, nil
		},
		initCliConfig: func(configAndStacksInfo schema.ConfigAndStacksInfo, processStacks bool) (schema.AtmosConfiguration, error) {
			return schema.AtmosConfiguration{}, nil
		},
		evaluateYqExpression: func(atmosConfig *schema.AtmosConfiguration, data any, yq string) (any, error) {
			return data, nil
		},
	}

	tests := []struct {
		name          string
		params        DescribeComponentParams
		pagerSetting  string
		expectPager   bool
		expectedError bool
	}{
		{
			name: "Test pager with YAML format",
			params: DescribeComponentParams{
				Component: "component-1",
				Stack:     "nonprod",
				Format:    "yaml",
			},
			pagerSetting: "less",
			expectPager:  true,
		},
		{
			name: "Test pager with JSON format",
			params: DescribeComponentParams{
				Component: "component-1",
				Stack:     "nonprod",
				Format:    "json",
			},
			pagerSetting: "more",
			expectPager:  true,
		},
		{
			name: "Test no pager with YAML format",
			params: DescribeComponentParams{
				Component: "component-1",
				Stack:     "nonprod",
				Format:    "yaml",
			},
			pagerSetting: "false",
			expectPager:  false,
		},
		{
			name: "Test no pager with JSON format",
			params: DescribeComponentParams{
				Component: "component-1",
				Stack:     "nonprod",
				Format:    "json",
			},
			pagerSetting: "off",
			expectPager:  false,
		},
		{
			name: "Test invalid format",
			params: DescribeComponentParams{
				Component: "component-1",
				Stack:     "nonprod",
				Format:    "invalid-format",
			},
			pagerSetting:  "less",
			expectPager:   true,
			expectedError: true,
		},
		{
			name: "Test pager with query",
			params: DescribeComponentParams{
				Component: "component-1",
				Stack:     "nonprod",
				Format:    "json",
				Query:     ".component",
			},
			pagerSetting: "less",
			expectPager:  true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			printOrWriteToFileCalled := false

			// Set up mock pager based on test expectation
			if test.expectPager {
				mockPager := pager.NewMockPageCreator(ctrl)
				if test.expectedError && test.params.Format == "invalid-format" {
					// The pager won't be called because viewConfig will return error before reaching pageCreator
				} else {
					mockPager.EXPECT().Run("component-1", gomock.Any()).Return(nil).Times(1)
				}
				mockedExec.pageCreator = mockPager
			} else {
				// For non-pager tests, we don't need to mock the pager as it won't be called
				mockedExec.pageCreator = nil
			}

			// Mock the initCliConfig to return a config with the test's pager setting
			mockedExec.initCliConfig = func(configAndStacksInfo schema.ConfigAndStacksInfo, processStacks bool) (schema.AtmosConfiguration, error) {
				return schema.AtmosConfiguration{
					Settings: schema.AtmosSettings{
						Terminal: schema.Terminal{
							Pager: test.pagerSetting,
						},
					},
				}, nil
			}

			// Mock printOrWriteToFile - this should only be called when pager is disabled or fails
			mockedExec.printOrWriteToFile = func(atmosConfig *schema.AtmosConfiguration, format string, file string, data any) error {
				printOrWriteToFileCalled = true
				if test.expectedError && test.params.Format == "invalid-format" {
					return DescribeConfigFormatError{format: "invalid-format"}
				}
				assert.Equal(t, test.params.Format, format)
				assert.Equal(t, "", file)
				assert.Equal(t, map[string]any{
					"component": "component-1",
				}, data)
				return nil
			}

			// Execute the command
			err := mockedExec.ExecuteDescribeComponentCmd(test.params)

			// Assert expectations
			if test.expectedError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			// When pager is enabled and successful, printOrWriteToFile should NOT be called (pager path returns early)
			// When pager is disabled, printOrWriteToFile SHOULD be called
			// When pager is enabled but fails with DescribeConfigFormatError, printOrWriteToFile should NOT be called (error path returns early)
			expectedPrintCall := !test.expectPager && !test.expectedError
			assert.Equal(t, expectedPrintCall, printOrWriteToFileCalled,
				"printOrWriteToFile call expectation mismatch for pager setting: %s", test.pagerSetting)
		})
	}
}

func TestExecuteDescribeComponentCmd_ErrorModeSilentEnablesDegradation(t *testing.T) {
	called := false
	d := &DescribeComponentExec{
		printOrWriteToFile: func(_ *schema.AtmosConfiguration, _ string, _ string, _ any) error {
			return nil
		},
		executeDescribeComponent: func(params *ExecuteDescribeComponentParams) (map[string]any, error) {
			called = true
			assert.Equal(t, OnErrorWarn, params.ErrorOptions.OnError)
			require.NotNil(t, params.ErrorOptions.OnWarning)
			return map[string]any{"component": params.Component}, nil
		},
		initCliConfig: func(_ schema.ConfigAndStacksInfo, _ bool) (schema.AtmosConfiguration, error) {
			return schema.AtmosConfiguration{}, nil
		},
	}

	err := d.ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component: "component-1",
		Stack:     "nonprod",
		Format:    "yaml",
		ErrorMode: "silent",
	})
	require.NoError(t, err)
	assert.True(t, called)
}

// TestExecuteDescribeComponentCmd_ProvenanceRendersViaContext covers the
// ExecuteDescribeComponentCmd provenance==true dispatch branch, which calls
// ExecuteDescribeComponentWithContext directly (not through the mockable
// d.executeDescribeComponent field) and renders the result via
// d.renderProvenance instead of the normal print/pager path. Writing to a
// file (rather than stdout) keeps the assertion self-contained. ErrorMode
// "warn" also exercises processStacks' onWarning != nil branch (routed
// through ProcessStacksWithDegradation → ProcessCustomYamlTagsLenient),
// which only ExecuteDescribeComponentWithContext's ErrorOptions plumbing
// reaches.
func TestExecuteDescribeComponentCmd_ProvenanceRendersViaContext(t *testing.T) {
	ClearBaseComponentConfigCache()
	ClearMergeContexts()
	ClearLastMergeContext()
	ClearFileContentCache()

	require.NoError(t, os.Unsetenv("ATMOS_CLI_CONFIG_PATH"))
	require.NoError(t, os.Unsetenv("ATMOS_BASE_PATH"))

	workDir := "../../examples/quick-start-advanced"
	t.Chdir(workDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	tmpFile := filepath.Join(t.TempDir(), "provenance-output.yaml")

	d := &DescribeComponentExec{
		initCliConfig:            cfg.InitCliConfig,
		executeDescribeComponent: ExecuteDescribeComponent,
		evaluateYqExpression:     u.EvaluateYqExpression,
		printOrWriteToFile: func(_ *schema.AtmosConfiguration, _ string, _ string, _ any) error {
			t.Fatal("printOrWriteToFile should not be called on the provenance render path")
			return nil
		},
	}

	err := d.ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component:            "kms-key",
		Stack:                "plat-ue2-dev",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Format:               "yaml",
		Provenance:           true,
		ProvenanceExplicit:   true,
		File:                 tmpFile,
		ErrorMode:            "warn",
	})
	require.NoError(t, err)

	content, readErr := os.ReadFile(tmpFile)
	require.NoError(t, readErr)
	assert.Contains(t, string(content), "vars:", "provenance-annotated YAML should contain the vars section")
}

// TestExecuteDescribeComponentCmd_ProvenanceRenderErrorPropagates covers the
// provenance render error branch: when d.renderProvenance fails (here, because the
// destination directory does not exist), ExecuteDescribeComponentCmd must surface
// that error to the caller rather than swallow it.
func TestExecuteDescribeComponentCmd_ProvenanceRenderErrorPropagates(t *testing.T) {
	ClearBaseComponentConfigCache()
	ClearMergeContexts()
	ClearLastMergeContext()
	ClearFileContentCache()

	require.NoError(t, os.Unsetenv("ATMOS_CLI_CONFIG_PATH"))
	require.NoError(t, os.Unsetenv("ATMOS_BASE_PATH"))

	workDir := "../../examples/quick-start-advanced"
	t.Chdir(workDir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	// A file path under a directory that doesn't exist makes the underlying
	// os.WriteFile call in writeOutputToFile fail, which is what renderProvenance
	// propagates.
	invalidFile := filepath.Join(t.TempDir(), "does-not-exist", "provenance-output.yaml")

	d := &DescribeComponentExec{
		initCliConfig:            cfg.InitCliConfig,
		executeDescribeComponent: ExecuteDescribeComponent,
		evaluateYqExpression:     u.EvaluateYqExpression,
		printOrWriteToFile: func(_ *schema.AtmosConfiguration, _ string, _ string, _ any) error {
			t.Fatal("printOrWriteToFile should not be called on the provenance render path")
			return nil
		},
	}

	err := d.ExecuteDescribeComponentCmd(DescribeComponentParams{
		Component:            "kms-key",
		Stack:                "plat-ue2-dev",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Format:               "yaml",
		Provenance:           true,
		ProvenanceExplicit:   true,
		File:                 invalidFile,
		ErrorMode:            "warn",
	})
	require.Error(t, err)

	_, statErr := os.Stat(invalidFile)
	assert.True(t, os.IsNotExist(statErr), "no output should have been written when the render failed")
}

func TestDescribeComponentWithOverridesSection(t *testing.T) {
	err := os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	if err != nil {
		t.Fatalf("Failed to unset 'ATMOS_CLI_CONFIG_PATH': %v", err)
	}

	err = os.Unsetenv("ATMOS_BASE_PATH")
	if err != nil {
		t.Fatalf("Failed to unset 'ATMOS_BASE_PATH': %v", err)
	}

	log.SetLevel(log.InfoLevel)
	log.SetOutput(os.Stdout)

	defer func() {
		// Delete the generated files and folders after the test
		err := os.RemoveAll(filepath.Join("..", "..", "components", "terraform", "mock", ".terraform"))
		assert.NoError(t, err)

		err = os.RemoveAll(filepath.Join("..", "..", "components", "terraform", "mock", "terraform.tfstate.d"))
		assert.NoError(t, err)
	}()

	// Define the working directory.
	workDir := "../../tests/fixtures/scenarios/atmos-overrides-section"
	t.Chdir(workDir)

	// Set ATMOS_CLI_CONFIG_PATH to CWD to isolate from repo's atmos.yaml.
	// This also disables parent directory search and git root discovery.
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	component := "c1"

	// `dev`
	res, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "dev",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err := u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a-dev")
	assert.Contains(t, y, "b: b-team2")
	assert.Contains(t, y, "c: c-team1")
	assert.Contains(t, y, "d: d")

	// `staging`
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "staging",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err = u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a-staging")
	assert.Contains(t, y, "b: b-team2")
	assert.Contains(t, y, "c: c-team1")
	assert.Contains(t, y, "d: d")

	// `prod`
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "prod",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err = u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a-prod")
	assert.Contains(t, y, "b: b-prod")
	assert.Contains(t, y, "c: c-prod")
	assert.Contains(t, y, "d: d")

	// `sandbox`
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "sandbox",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err = u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a-team2")
	assert.Contains(t, y, "b: b-team2")
	assert.Contains(t, y, "c: c-team1")
	assert.Contains(t, y, "d: d")

	// `test`
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "test",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err = u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a-test-2")
	assert.Contains(t, y, "b: b-test")
	assert.Contains(t, y, "c: c-team1")
	assert.Contains(t, y, "d: d")

	// `test2`
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "test2",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err = u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a")
	assert.Contains(t, y, "b: b")
	assert.Contains(t, y, "c: c")
	assert.Contains(t, y, "d: d")
	// `catalog/overrides` (with its `retry` override) is imported after `catalog/c1`,
	// so it must not apply — same file-scoping rule as the `vars` override above.
	assert.NotContains(t, y, "retry:")

	// `test3`
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "test3",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	y, err = u.ConvertToYAML(res)
	assert.Nil(t, err)
	assert.Contains(t, y, "a: a-overridden")
	assert.Contains(t, y, "b: b-overridden")
	assert.Contains(t, y, "c: c")
	assert.Contains(t, y, "d: d")
	// `catalog/overrides` (with its `retry` override) is imported before `catalog/c1`,
	// so the retry policy from the mixin-style overrides file must apply here — the
	// same mechanism documented for sharing a `retry` policy via a mixin.
	assert.Contains(t, y, "max_attempts: 5")
	assert.Contains(t, y, "- /GOAWAY/")
}

func TestDescribeComponent_Packer(t *testing.T) {
	log.SetLevel(log.InfoLevel)
	log.SetOutput(os.Stdout)

	// Define the working directory.
	workDir := "../../tests/fixtures/scenarios/packer"
	t.Chdir(workDir)

	// Set ATMOS_CLI_CONFIG_PATH to CWD to isolate from repo's atmos.yaml.
	// This also disables parent directory search and git root discovery.
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	atmosConfig := schema.AtmosConfiguration{
		Logs: schema.Logs{
			Level: "Info",
		},
	}

	component := "aws/bastion"

	res, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "prod",
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	val, err := u.EvaluateYqExpression(&atmosConfig, res, ".vars.ami_tags.SourceAMI")
	assert.Nil(t, err)
	assert.Equal(t, "ami-0013ceeff668b979b", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".stack")
	assert.Nil(t, err)
	assert.Equal(t, "prod", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".vars.assume_role_arn")
	assert.Nil(t, err)
	assert.Equal(t, "arn:aws:iam::PROD_ACCOUNT_ID:role/ROLE_NAME", val)
}

func TestDescribeComponent_Ansible(t *testing.T) {
	log.SetLevel(log.InfoLevel)
	log.SetOutput(os.Stdout)

	// Define the working directory.
	workDir := "../../examples/demo-ansible"
	t.Chdir(workDir)

	// Set ATMOS_CLI_CONFIG_PATH to CWD to isolate from repo's atmos.yaml.
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	atmosConfig := schema.AtmosConfiguration{
		Logs: schema.Logs{
			Level: "Info",
		},
	}

	component := "hello-world"

	// Test detecting ansible component in dev stack.
	res, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "dev",
		ProcessTemplates:     false,
		ProcessYamlFunctions: false,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	val, err := u.EvaluateYqExpression(&atmosConfig, res, ".vars.app_name")
	assert.Nil(t, err)
	assert.Equal(t, "my-app", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".vars.app_version")
	assert.Nil(t, err)
	assert.Equal(t, "1.0.0-dev", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".component_info.component_type")
	assert.Nil(t, err)
	assert.Equal(t, "ansible", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".stack")
	assert.Nil(t, err)
	assert.Equal(t, "dev", val)

	// Test prod stack with overrides.
	res, err = ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component:            component,
		Stack:                "prod",
		ProcessTemplates:     false,
		ProcessYamlFunctions: false,
		Skip:                 nil,
		AuthManager:          nil,
	})
	assert.NoError(t, err)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".vars.app_version")
	assert.Nil(t, err)
	assert.Equal(t, "2.0.0", val)

	val, err = u.EvaluateYqExpression(&atmosConfig, res, ".vars.app_port")
	assert.Nil(t, err)
	assert.Equal(t, 443, val)
}

func TestDescribeComponentWithProvenance(t *testing.T) {
	// Clear cache to ensure fresh processing.
	ClearBaseComponentConfigCache()
	ClearMergeContexts()
	ClearLastMergeContext()
	ClearFileContentCache()

	err := os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
	if err != nil {
		t.Fatalf("Failed to unset 'ATMOS_CLI_CONFIG_PATH': %v", err)
	}

	err = os.Unsetenv("ATMOS_BASE_PATH")
	if err != nil {
		t.Fatalf("Failed to unset 'ATMOS_BASE_PATH': %v", err)
	}

	log.SetLevel(log.InfoLevel)
	log.SetOutput(os.Stdout)

	// Define the working directory - using quick-start-advanced as it has a good mix of configs.
	workDir := "../../examples/quick-start-advanced"
	t.Chdir(workDir)

	// Set ATMOS_CLI_CONFIG_PATH to CWD to isolate from repo's atmos.yaml.
	// This also disables parent directory search and git root discovery.
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	component := "kms-key"
	stack := "plat-ue2-dev"

	// Initialize atmosConfig with provenance tracking enabled
	var configAndStacksInfo schema.ConfigAndStacksInfo
	configAndStacksInfo.ComponentFromArg = component
	configAndStacksInfo.Stack = stack
	atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, true)
	assert.NoError(t, err)
	atmosConfig.TrackProvenance = true

	// Execute with provenance enabled using ExecuteDescribeComponentWithContext
	result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
		AtmosConfig:          &atmosConfig,
		Component:            component,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
		Skip:                 nil,
	})
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.NotNil(t, result.MergeContext, "MergeContext should not be nil when provenance is enabled")
	assert.True(t, result.MergeContext.IsProvenanceEnabled(), "MergeContext should have provenance enabled")

	// Verify component section is populated
	assert.NotNil(t, result.ComponentSection)
	assert.NotEmpty(t, result.ComponentSection)

	// Verify MergeContext is populated
	assert.NotNil(t, result.MergeContext, "MergeContext should not be nil when provenance is enabled")
	assert.True(t, result.MergeContext.IsProvenanceEnabled(), "MergeContext should have provenance enabled")

	// Verify provenance data exists
	provenancePaths := result.MergeContext.GetProvenancePaths()
	assert.NotEmpty(t, provenancePaths, "Provenance paths should not be empty")

	// Verify we have provenance entries for vars fields.
	// Check for any vars-related paths rather than specific ones to avoid platform-specific issues.
	foundVarsPath := false
	varsPathsFound := []string{}
	for _, path := range provenancePaths {
		entries := result.MergeContext.GetProvenance(path)
		if len(entries) > 0 {
			// Check for any vars.* path.
			if strings.Contains(path, "vars.") {
				foundVarsPath = true
				varsPathsFound = append(varsPathsFound, path)
				// Verify the entry has file and line information
				assert.NotEmpty(t, entries[0].File, "Provenance entry for %s should have a file", path)
				assert.Greater(t, entries[0].Line, 0, "Provenance entry for %s should have a line number", path)
			}
		}
	}

	// At least one vars path should be found.
	if !foundVarsPath {
		t.Logf("No vars.* paths found in provenance. Available paths: %v", provenancePaths)
	}
	assert.True(t, foundVarsPath, "Should find provenance for at least one vars field. Found vars paths: %v", varsPathsFound)

	// Filter computed fields
	filtered := FilterComputedFields(result.ComponentSection)

	// Verify filtered section only has stack-defined fields. Mirrors FilterComputedFields'
	// fieldsToKeep exactly so this doesn't drift out of sync as more type-specific
	// sections (helm/kubernetes) are added to the whitelist.
	allowedFields := []string{
		"vars", "settings", "env", "backend", "metadata", "overrides", "providers", "imports",
		"dependencies", "component", "hooks",
		"chart", "values", "values_files", "repositories",
		"provider", "paths", "manifests", "render", "generate", "source", "provision",
	}
	for k := range filtered {
		assert.Contains(t, allowedFields, k, "Filtered component section should only contain stack-defined fields")
	}

	// Verify computed fields are removed
	computedFields := []string{"atmos_component", "atmos_stack", "component_info", "cli_args", "sources", "deps", "workspace"}
	for _, field := range computedFields {
		assert.NotContains(t, filtered, field, "Filtered component section should not contain computed field: %s", field)
	}

	// Verify expected fields exist
	assert.Contains(t, filtered, "vars", "Should contain vars")
	assert.Contains(t, filtered, "settings", "Should contain settings")

	// Verify vars content
	vars, ok := filtered["vars"].(map[string]any)
	assert.True(t, ok, "vars should be a map")
	assert.NotEmpty(t, vars, "vars should not be empty")
	assert.Contains(t, vars, "enable_key_rotation", "vars should contain 'enable_key_rotation'")
	assert.Contains(t, vars, "name", "vars should contain 'name'")

	// Verify we can convert to YAML without errors
	yamlBytes, err := u.ConvertToYAML(filtered)
	assert.NoError(t, err)
	assert.NotEmpty(t, yamlBytes)

	// Verify YAML contains expected content
	yamlStr := yamlBytes
	assert.Contains(t, yamlStr, "vars:", "YAML should contain vars")
	assert.Contains(t, yamlStr, "enable_key_rotation:", "YAML should contain enable_key_rotation")

	// Verify YAML structure doesn't have unwanted top-level keys
	// (We already verified this in the filtered map checks above, but double-check in YAML)
	lines := strings.Split(yamlStr, "\n")
	topLevelKeys := make(map[string]bool)
	for _, line := range lines {
		// Check for non-indented lines (top-level keys)
		if len(line) > 0 && !strings.HasPrefix(line, " ") && strings.Contains(line, ":") {
			key := strings.Split(line, ":")[0]
			topLevelKeys[key] = true
		}
	}

	// Verify computed fields are not top-level keys
	assert.False(t, topLevelKeys["component_info"], "component_info should not be a top-level key")
	assert.False(t, topLevelKeys["atmos_cli_config"], "atmos_cli_config should not be a top-level key")
	assert.False(t, topLevelKeys["sources"], "sources should not be a top-level key")
	assert.False(t, topLevelKeys["deps"], "deps should not be a top-level key")
	assert.False(t, topLevelKeys["workspace"], "workspace should not be a top-level key")

	t.Logf("Successfully tested provenance tracking with %d provenance paths", len(provenancePaths))
}

func TestFilterComputedFields(t *testing.T) {
	tests := []struct {
		name     string
		input    map[string]any
		expected map[string]any
	}{
		{
			name: "Filters out all computed fields",
			input: map[string]any{
				"vars":             map[string]any{"key": "value"},
				"settings":         map[string]any{"setting": "value"},
				"atmos_component":  "test-component",
				"atmos_stack":      "test-stack",
				"component_info":   map[string]any{"path": "/some/path"},
				"cli_args":         []string{"arg1"},
				"sources":          []string{"file1.yaml"},
				"deps":             []string{"dep1"},
				"workspace":        "default",
				"atmos_cli_config": map[string]any{"base_path": "."},
				"spacelift_stack":  "stack-name",
				"atlantis_project": "project-name",
				"atmos_stack_file": "stack.yaml",
				"atmos_manifest":   "manifest.yaml",
			},
			expected: map[string]any{
				"vars":     map[string]any{"key": "value"},
				"settings": map[string]any{"setting": "value"},
			},
		},
		{
			name: "Keeps only allowed fields",
			input: map[string]any{
				"vars":      map[string]any{"enabled": true},
				"env":       map[string]any{"VAR": "value"},
				"backend":   map[string]any{"type": "s3"},
				"metadata":  map[string]any{"type": "real"},
				"overrides": map[string]any{"key": "val"},
				"providers": map[string]any{"aws": "config"},
				"settings":  map[string]any{"key": "val"},
				"component": map[string]any{"name": "vpc"},
				"hooks":     map[string]any{"before": []string{"validate"}},
			},
			expected: map[string]any{
				"vars":      map[string]any{"enabled": true},
				"env":       map[string]any{"VAR": "value"},
				"backend":   map[string]any{"type": "s3"},
				"metadata":  map[string]any{"type": "real"},
				"overrides": map[string]any{"key": "val"},
				"providers": map[string]any{"aws": "config"},
				"settings":  map[string]any{"key": "val"},
				"component": map[string]any{"name": "vpc"},
				"hooks":     map[string]any{"before": []string{"validate"}},
			},
		},
		{
			// Discovered via field-testing PR #2992: "flags" was absent from this
			// allowlist, so a component's resolved terraform CLI flag defaults were
			// silently hidden from `atmos describe component`'s default output.
			name: "Keeps flags section",
			input: map[string]any{
				"flags": map[string]any{"lock_timeout": "5m"},
			},
			expected: map[string]any{
				"flags": map[string]any{"lock_timeout": "5m"},
			},
		},
		{
			// Issue #3218: native Helm components define `chart`, `values`, and
			// `values_files` (the primary Helm configuration), which were absent from
			// this allowlist and therefore hidden from the default `describe component`
			// output. They must survive the schema filter, while Atmos-computed
			// bookkeeping (e.g. atmos_component) is still removed.
			name: "Keeps native Helm chart, values, and values_files (#3218)",
			input: map[string]any{
				"chart":           ".",
				"values":          map[string]any{"replicaCount": 2},
				"values_files":    []any{"values.yaml"},
				"vars":            map[string]any{"stage": "dev"},
				"atmos_component": "demo",
				"deps":            []any{"dep1"},
			},
			expected: map[string]any{
				"chart":        ".",
				"values":       map[string]any{"replicaCount": 2},
				"values_files": []any{"values.yaml"},
				"vars":         map[string]any{"stage": "dev"},
			},
		},
		{
			name:     "Handles empty input",
			input:    map[string]any{},
			expected: map[string]any{},
		},
		{
			name:     "Handles nil input",
			input:    nil,
			expected: map[string]any{},
		},
		{
			name: "Keeps helm-specific fields",
			input: map[string]any{
				"chart":           "some-chart",
				"values":          map[string]any{"key": "value"},
				"values_files":    []string{"values.yaml"},
				"repositories":    []any{map[string]any{"name": "repo"}},
				"atmos_component": "test-component",
			},
			expected: map[string]any{
				"chart":        "some-chart",
				"values":       map[string]any{"key": "value"},
				"values_files": []string{"values.yaml"},
				"repositories": []any{map[string]any{"name": "repo"}},
			},
		},
		{
			name: "Keeps kubernetes-specific fields",
			input: map[string]any{
				"provider":        "kubectl",
				"paths":           []string{"manifests/"},
				"manifests":       map[string]any{"key": "value"},
				"render":          map[string]any{"output": "yaml"},
				"generate":        map[string]any{"enabled": true},
				"source":          map[string]any{"uri": "github.com/acme/manifests"},
				"provision":       map[string]any{"default": "cluster"},
				"atmos_component": "test-component",
			},
			expected: map[string]any{
				"provider":  "kubectl",
				"paths":     []string{"manifests/"},
				"manifests": map[string]any{"key": "value"},
				"render":    map[string]any{"output": "yaml"},
				"generate":  map[string]any{"enabled": true},
				"source":    map[string]any{"uri": "github.com/acme/manifests"},
				"provision": map[string]any{"default": "cluster"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FilterComputedFields(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestDescribeComponentFilter(t *testing.T) {
	assert.Equal(t, describeComponentFilterSchema, describeComponentFilter(nil))
	assert.Equal(t, describeComponentFilterSchema, describeComponentFilter(&schema.AtmosConfiguration{}))
	assert.Equal(t, describeComponentFilterSchema, describeComponentFilter(&schema.AtmosConfiguration{
		Describe: schema.Describe{Component: schema.DescribeComponentSettings{Filter: "unexpected"}},
	}))
	assert.Equal(t, describeComponentFilterFull, describeComponentFilter(&schema.AtmosConfiguration{
		Describe: schema.Describe{Component: schema.DescribeComponentSettings{Filter: describeComponentFilterFull}},
	}))
}

// TestDescribeComponentSchemaFilterKeepsHelmValuesAndChart is the end-to-end regression
// test for issue #3218: running the real describe-component pipeline against the native
// Helm example and applying the default `schema` filter must surface the user-definable
// `chart` and `values` sections (previously dropped by the allowlist) while still hiding
// Atmos-computed bookkeeping. It uses the local examples/helm fixture and runs offline
// (the `demo` component uses a local chart, no cluster or network access).
func TestDescribeComponentSchemaFilterKeepsHelmValuesAndChart(t *testing.T) {
	// Clear caches to ensure fresh processing.
	ClearBaseComponentConfigCache()
	ClearMergeContexts()
	ClearLastMergeContext()
	ClearFileContentCache()

	// Isolate from the repo's atmos.yaml and any inherited env.
	t.Chdir("../../examples/helm")
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	t.Setenv("ATMOS_BASE_PATH", "")

	component := "demo"
	stack := "dev"

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{
		ComponentFromArg: component,
		Stack:            stack,
	}, true)
	require.NoError(t, err)

	// The default filter is the schema filter, which is the path under test.
	require.Equal(t, describeComponentFilterSchema, describeComponentFilter(&atmosConfig))

	section, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		AtmosConfig:          &atmosConfig,
		Component:            component,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
	})
	require.NoError(t, err)
	require.NotEmpty(t, section)

	// Before filtering, the full section carries the Helm sections and the computed fields.
	require.Contains(t, section, "chart", "unfiltered section should contain the Helm chart")
	require.Contains(t, section, "values", "unfiltered section should contain the Helm values")

	filtered := FilterComputedFields(section)

	// The native Helm sections the allowlist previously dropped must now survive (#3218).
	assert.Equal(t, ".", filtered["chart"], "schema filter must keep the Helm 'chart' section")
	values, ok := filtered["values"].(map[string]any)
	require.True(t, ok, "schema filter must keep the Helm 'values' section as a map")
	assert.Equal(t, 2, values["replicaCount"], "Helm values content must be preserved intact")

	// Atmos-computed bookkeeping must still be dropped by the schema filter.
	for _, computed := range []string{"atmos_cli_config", "atmos_component", "atmos_stack", "component_info", "sources", "deps"} {
		assert.NotContains(t, filtered, computed, "schema filter must drop computed field %q", computed)
	}
}

func TestFilterAbstractComponents(t *testing.T) {
	tests := []struct {
		name     string
		input    map[string]any
		expected []string
	}{
		{
			name:     "nil input returns empty slice",
			input:    nil,
			expected: []string{},
		},
		{
			name:     "empty map returns empty slice",
			input:    map[string]any{},
			expected: []string{},
		},
		{
			name: "components without metadata are included",
			input: map[string]any{
				"vpc": map[string]any{
					"vars": map[string]any{"enabled": true},
				},
				"eks": map[string]any{
					"vars": map[string]any{"cluster_name": "test"},
				},
			},
			expected: []string{"vpc", "eks"},
		},
		{
			name: "abstract components are excluded",
			input: map[string]any{
				"base-component": map[string]any{
					"metadata": map[string]any{
						"type": "abstract",
					},
				},
				"real-component": map[string]any{
					"metadata": map[string]any{
						"type": "real",
					},
				},
			},
			expected: []string{"real-component"},
		},
		{
			name: "disabled components are excluded",
			input: map[string]any{
				"disabled-component": map[string]any{
					"metadata": map[string]any{
						"enabled": false,
					},
				},
				"enabled-component": map[string]any{
					"metadata": map[string]any{
						"enabled": true,
					},
				},
			},
			expected: []string{"enabled-component"},
		},
		{
			name: "non-map component values are included",
			input: map[string]any{
				"simple-value": "not-a-map",
				"real-component": map[string]any{
					"vars": map[string]any{},
				},
			},
			expected: []string{"simple-value", "real-component"},
		},
		{
			name: "mixed abstract and real components",
			input: map[string]any{
				"abstract-base": map[string]any{
					"metadata": map[string]any{"type": "abstract"},
				},
				"concrete-vpc": map[string]any{
					"metadata": map[string]any{"type": "real"},
				},
				"disabled-rds": map[string]any{
					"metadata": map[string]any{"enabled": false},
				},
				"active-eks": map[string]any{
					"vars": map[string]any{"name": "cluster"},
				},
			},
			expected: []string{"concrete-vpc", "active-eks"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := FilterAbstractComponents(tt.input)
			// Sort both slices for consistent comparison since map iteration order is random.
			assert.ElementsMatch(t, tt.expected, result)
		})
	}
}

func TestWriteOutputToFile(t *testing.T) {
	tests := []struct {
		name        string
		file        string
		content     string
		expectWrite bool
		expectError bool
	}{
		{
			name:        "empty file path returns nil without writing",
			file:        "",
			content:     "test content",
			expectWrite: false,
			expectError: false,
		},
		{
			name:        "valid file path writes content",
			file:        "test-output.txt",
			content:     "test content to write",
			expectWrite: true,
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.expectWrite {
				tempDir := t.TempDir()
				filePath := filepath.Join(tempDir, tt.file)

				err := writeOutputToFile(filePath, tt.content)

				if tt.expectError {
					assert.Error(t, err)
				} else {
					assert.NoError(t, err)
					// Verify file was written.
					content, readErr := os.ReadFile(filePath)
					assert.NoError(t, readErr)
					assert.Equal(t, tt.content, string(content))
				}
			} else {
				err := writeOutputToFile(tt.file, tt.content)
				assert.NoError(t, err)
			}
		})
	}
}

func TestWriteOutputToFile_InvalidPath(t *testing.T) {
	// Test writing to an invalid path.
	err := writeOutputToFile("/nonexistent/directory/file.txt", "content")
	assert.Error(t, err)
}

func TestExtractImportsList(t *testing.T) {
	tests := []struct {
		name     string
		input    map[string]any
		expected []string
	}{
		{
			name:     "missing imports key returns nil",
			input:    map[string]any{"vars": map[string]any{}},
			expected: nil,
		},
		{
			name:     "empty []any imports returns nil",
			input:    map[string]any{"imports": []any{}},
			expected: nil,
		},
		{
			name:     "empty []string imports returns nil",
			input:    map[string]any{"imports": []string{}},
			expected: nil,
		},
		{
			name: "[]any with string values converted correctly",
			input: map[string]any{
				"imports": []any{"base.yaml", "common.yaml", "overrides.yaml"},
			},
			expected: []string{"base.yaml", "common.yaml", "overrides.yaml"},
		},
		{
			name: "[]string passed through correctly",
			input: map[string]any{
				"imports": []string{"stack1.yaml", "stack2.yaml"},
			},
			expected: []string{"stack1.yaml", "stack2.yaml"},
		},
		{
			name: "non-string elements in []any are skipped",
			input: map[string]any{
				"imports": []any{"valid.yaml", 123, "another.yaml", nil},
			},
			expected: []string{"valid.yaml", "another.yaml"},
		},
		{
			name:     "nil imports returns nil",
			input:    map[string]any{"imports": nil},
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractImportsList(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestExecuteDescribeComponentCmd_MocksModeReachesConfigInit verifies the --use-mocks=<mode>
// override is carried into config initialization, where it is applied to
// components.terraform.mocks.mode, and that UseMocks reaches the describe call.
func TestExecuteDescribeComponentCmd_MocksModeReachesConfigInit(t *testing.T) {
	for _, mode := range []string{"", "fallback", "always"} {
		t.Run("mode="+mode, func(t *testing.T) {
			var initInfo schema.ConfigAndStacksInfo
			var describeParams *ExecuteDescribeComponentParams

			mockedExec := &DescribeComponentExec{
				printOrWriteToFile:    func(*schema.AtmosConfiguration, string, string, any) error { return nil },
				IsTTYSupportForStdout: func() bool { return false },
				initCliConfig: func(info schema.ConfigAndStacksInfo, _ bool) (schema.AtmosConfiguration, error) {
					initInfo = info
					return schema.AtmosConfiguration{}, nil
				},
				executeDescribeComponent: func(params *ExecuteDescribeComponentParams) (map[string]any, error) {
					describeParams = params
					return map[string]any{}, nil
				},
				evaluateYqExpression: func(_ *schema.AtmosConfiguration, data any, _ string) (any, error) { return data, nil },
			}

			err := mockedExec.ExecuteDescribeComponentCmd(DescribeComponentParams{
				Component: "vpc",
				Stack:     "dev",
				Format:    "yaml",
				UseMocks:  true,
				MocksMode: mode,
			})

			require.NoError(t, err)
			assert.Equal(t, mode, initInfo.MocksMode)
			require.NotNil(t, describeParams)
			assert.True(t, describeParams.UseMocks)
		})
	}
}

// writeComponentTypeDetectionFixture writes a stack-only fixture into a temp dir, points
// ATMOS_CLI_CONFIG_PATH at it and changes into it. The fixture needs no cloud access: the
// consumer components reference producers that are intentionally absent from the stack.
func writeComponentTypeDetectionFixture(t *testing.T, stackYAML string) {
	t.Helper()

	dir := t.TempDir()
	atmosYAML := `base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"
  name_template: "{{ .vars.stage }}"
templates:
  settings:
    enabled: true
    gomplate:
      enabled: true
logs:
  level: Info
`
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(atmosYAML), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(stackYAML), 0o644))

	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
}

// TestDescribeComponent_MissingProducerReportsProducer verifies that a consumer whose YAML
// functions or templates reference a producer that does not exist reports the producer as
// the missing component, never the consumer that does exist in the stack.
func TestDescribeComponent_MissingProducerReportsProducer(t *testing.T) {
	const stackYAML = `vars:
  stage: dev
components:
  terraform:
    consumer-tf-output:
      vars:
        value: !terraform.output missing-producer dev out
    consumer-tf-template:
      vars:
        value: '{{ (atmos.Component "missing-producer" "dev").outputs.out }}'
    consumer-tf-cfn-output:
      vars:
        value: !aws.cloudformation.output missing-producer dev Out
  helmfile:
    consumer-hf-cfn-output:
      vars:
        value: !aws.cloudformation.output missing-producer dev Out
  aws/cloudformation:
    consumer-cfn-output:
      path: template.yaml
      stack_name: consumer
      vars:
        value: !aws.cloudformation.output missing-producer dev Out
`
	tests := []struct {
		name      string
		component string
	}{
		{name: "terraform consumer with !terraform.output", component: "consumer-tf-output"},
		{name: "terraform consumer with atmos.Component template", component: "consumer-tf-template"},
		{name: "terraform consumer with !aws.cloudformation.output", component: "consumer-tf-cfn-output"},
		{name: "helmfile consumer with !aws.cloudformation.output", component: "consumer-hf-cfn-output"},
		{name: "cloudformation consumer with !aws.cloudformation.output", component: "consumer-cfn-output"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeComponentTypeDetectionFixture(t, stackYAML)

			_, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
				Component:            tt.component,
				Stack:                "dev",
				ProcessTemplates:     true,
				ProcessYamlFunctions: true,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "missing-producer", "the producer must be named")
			assert.NotContains(t, err.Error(), "`"+tt.component+"`", "the existing consumer must not be reported as missing")
		})
	}
}

// TestDescribeComponent_AutoDetectsEachComponentType verifies that a component is found under
// whichever component type defines it when the caller does not name the type.
func TestDescribeComponent_AutoDetectsEachComponentType(t *testing.T) {
	const stackYAML = `vars:
  stage: dev
components:
  terraform:
    app-terraform:
      vars: {}
  helmfile:
    app-helmfile:
      vars: {}
  packer:
    app-packer:
      vars: {}
  ansible:
    app-ansible:
      vars: {}
  container:
    app-container:
      vars: {}
  emulator:
    app-emulator:
      vars: {}
  kubernetes:
    app-kubernetes:
      vars: {}
  helm:
    app-helm:
      vars: {}
  aws/cloudformation:
    app-cloudformation:
      path: template.yaml
      stack_name: app
      vars: {}
`
	tests := []struct {
		componentType string
	}{
		{componentType: cfg.TerraformComponentType},
		{componentType: cfg.HelmfileComponentType},
		{componentType: cfg.PackerComponentType},
		{componentType: cfg.AnsibleComponentType},
		{componentType: cfg.ContainerComponentType},
		{componentType: cfg.EmulatorComponentType},
		{componentType: cfg.KubernetesComponentType},
		{componentType: cfg.HelmComponentType},
		{componentType: cfg.CloudFormationComponentType},
	}

	for _, tt := range tests {
		t.Run(tt.componentType, func(t *testing.T) {
			writeComponentTypeDetectionFixture(t, stackYAML)

			result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
				Component: "app-" + strings.TrimPrefix(tt.componentType, "aws/"),
				Stack:     "dev",
			})
			require.NoError(t, err)
			assert.Equal(t, tt.componentType, result.ComponentSection[cfg.ComponentTypeSectionName])
			assert.Equal(t, "dev", result.ComponentSection["stack"])
		})
	}
}

// TestDescribeComponent_AutoDetectErrors verifies the errors reported by component type
// auto-detection when no type, or more than one type, defines the component.
func TestDescribeComponent_AutoDetectErrors(t *testing.T) {
	const stackYAML = `vars:
  stage: dev
components:
  terraform:
    shared-name:
      vars: {}
  helmfile:
    other-name:
      vars: {}
`
	// A name that two types share is rejected while the stack is processed (FR-016).
	const sharedYAML = `vars:
  stage: dev
components:
  terraform:
    shared-name:
      vars: {}
  helmfile:
    shared-name:
      vars: {}
`
	tests := []struct {
		name        string
		stackYAML   string
		formatted   bool
		component   string
		stack       string
		wantErr     error
		wantMessage string
	}{
		{
			name:        "component defined in no type is not found",
			component:   "nope",
			stack:       "dev",
			wantErr:     errUtils.ErrInvalidComponent,
			wantMessage: "Could not find the component `nope` in the stack `dev`",
		},
		{
			name:        "component in a missing stack is not found",
			component:   "shared-name",
			stack:       "prod",
			wantErr:     errUtils.ErrInvalidComponent,
			wantMessage: "Could not find the component `shared-name` in the stack `prod`",
		},
		{
			name:        "component defined under two types is a duplicate",
			stackYAML:   sharedYAML,
			component:   "shared-name",
			stack:       "dev",
			formatted:   true,
			wantErr:     errUtils.ErrDuplicateComponentName,
			wantMessage: "helmfile and terraform",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			yaml := tt.stackYAML
			if yaml == "" {
				yaml = stackYAML
			}
			writeComponentTypeDetectionFixture(t, yaml)

			_, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
				Component: tt.component,
				Stack:     tt.stack,
			})
			require.ErrorIs(t, err, tt.wantErr)
			message := err.Error()
			if tt.formatted {
				// The names of the two types are in the error explanation, which only the formatter prints.
				message = errUtils.Format(err, errUtils.FormatterConfig{})
			}
			assert.Contains(t, message, tt.wantMessage)
		})
	}
}

// TestDescribeComponent_AutoDetectKeysOnStackComponentName verifies that detection is by the
// component's key in the stack, so abstract components, components inheriting through
// metadata.inherits and keys that differ from their directory still resolve.
func TestDescribeComponent_AutoDetectKeysOnStackComponentName(t *testing.T) {
	const stackYAML = `vars:
  stage: dev
components:
  terraform:
    base:
      metadata:
        type: abstract
        component: vpc
      vars: {}
    child:
      metadata:
        inherits:
          - base
      vars: {}
    disabled:
      metadata:
        enabled: false
        component: vpc
      vars: {}
`
	tests := []struct {
		name          string
		component     string
		wantComponent string
	}{
		{name: "abstract component", component: "base", wantComponent: "vpc"},
		{name: "component inheriting an abstract base", component: "child", wantComponent: "vpc"},
		{name: "disabled component", component: "disabled", wantComponent: "vpc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeComponentTypeDetectionFixture(t, stackYAML)

			result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
				Component: tt.component,
				Stack:     "dev",
			})
			require.NoError(t, err)
			assert.Equal(t, cfg.TerraformComponentType, result.ComponentSection[cfg.ComponentTypeSectionName])
			assert.Equal(t, tt.wantComponent, result.ComponentSection[cfg.ComponentSectionName])
		})
	}
}

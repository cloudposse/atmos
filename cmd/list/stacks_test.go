//nolint:dupl // Test structure similarity is intentional for consistency
package list

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// TestListStacksFlags tests that the list stacks command has the correct flags.
func TestListStacksFlags(t *testing.T) {
	cmd := &cobra.Command{
		Use:   "stacks",
		Short: "List all Atmos stacks or stacks for a specific component",
		Long:  "This command lists all Atmos stacks, or filters the list to show only the stacks associated with a specified component.",
		Args:  cobra.NoArgs,
	}

	cmd.PersistentFlags().StringP("component", "c", "", "List all stacks that contain the specified component")

	componentFlag := cmd.PersistentFlags().Lookup("component")
	assert.NotNil(t, componentFlag, "Expected component flag to exist")
	assert.Equal(t, "", componentFlag.DefValue)
	assert.Equal(t, "c", componentFlag.Shorthand)
}

// TestListStacksValidatesArgs tests that the command validates arguments.
func TestListStacksValidatesArgs(t *testing.T) {
	cmd := &cobra.Command{
		Use:  "stacks",
		Args: cobra.NoArgs,
	}

	err := cmd.ValidateArgs([]string{})
	assert.NoError(t, err, "Validation should pass with no arguments")

	err = cmd.ValidateArgs([]string{"extra"})
	assert.Error(t, err, "Validation should fail with arguments")
}

// TestListStacksCommand tests the stacks command structure.
func TestListStacksCommand(t *testing.T) {
	assert.Equal(t, "stacks", stacksCmd.Use)
	assert.Contains(t, stacksCmd.Short, "List all Atmos stacks")
	assert.NotNil(t, stacksCmd.RunE)

	// Check that NoArgs validator is set
	err := stacksCmd.Args(stacksCmd, []string{"unexpected"})
	assert.Error(t, err, "Should reject extra arguments")

	err = stacksCmd.Args(stacksCmd, []string{})
	assert.NoError(t, err, "Should accept no arguments")
}

// TestListStacksWithOptions_EmptyComponent tests listing all stacks.
func TestListStacksWithOptions_EmptyComponent(t *testing.T) {
	opts := &StacksOptions{
		Component: "",
	}

	// Test that the options are properly structured
	assert.Equal(t, "", opts.Component)
}

// TestListStacksWithOptions_WithComponent tests filtering by component.
func TestListStacksWithOptions_WithComponent(t *testing.T) {
	opts := &StacksOptions{
		Component: "vpc",
	}

	// Test that the options are properly structured
	assert.Equal(t, "vpc", opts.Component)
}

// TestStacksOptions tests the StacksOptions structure.
func TestStacksOptions(t *testing.T) {
	testCases := []struct {
		name              string
		opts              *StacksOptions
		expectedComponent string
	}{
		{
			name:              "with component",
			opts:              &StacksOptions{Component: "database"},
			expectedComponent: "database",
		},
		{
			name:              "without component",
			opts:              &StacksOptions{},
			expectedComponent: "",
		},
		{
			name:              "with complex component name",
			opts:              &StacksOptions{Component: "my-vpc-component"},
			expectedComponent: "my-vpc-component",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expectedComponent, tc.opts.Component)
		})
	}
}

// TestStacksOptions_AllFields tests all fields in StacksOptions.
func TestStacksOptions_AllFields(t *testing.T) {
	testCases := []struct {
		name            string
		opts            *StacksOptions
		expectedComp    string
		expectedFormat  string
		expectedColumns []string
		expectedSort    string
		expectedProv    bool
	}{
		{
			name: "All fields populated",
			opts: &StacksOptions{
				Component:  "vpc",
				Format:     "table",
				Columns:    []string{"stack", "component"},
				Sort:       "stack:asc",
				Provenance: true,
			},
			expectedComp:    "vpc",
			expectedFormat:  "table",
			expectedColumns: []string{"stack", "component"},
			expectedSort:    "stack:asc",
			expectedProv:    true,
		},
		{
			name:            "Empty options",
			opts:            &StacksOptions{},
			expectedComp:    "",
			expectedFormat:  "",
			expectedColumns: nil,
			expectedSort:    "",
			expectedProv:    false,
		},
		{
			name: "Format options",
			opts: &StacksOptions{
				Format: "json",
			},
			expectedComp:   "",
			expectedFormat: "json",
			expectedSort:   "",
			expectedProv:   false,
		},
		{
			name: "Tree format with provenance",
			opts: &StacksOptions{
				Format:     "tree",
				Provenance: true,
			},
			expectedComp:   "",
			expectedFormat: "tree",
			expectedProv:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expectedComp, tc.opts.Component)
			assert.Equal(t, tc.expectedFormat, tc.opts.Format)
			assert.Equal(t, tc.expectedColumns, tc.opts.Columns)
			assert.Equal(t, tc.expectedSort, tc.opts.Sort)
			assert.Equal(t, tc.expectedProv, tc.opts.Provenance)
		})
	}
}

// TestBuildStackFilters tests filter building.
func TestBuildStackFilters(t *testing.T) {
	testCases := []struct {
		name          string
		opts          *StacksOptions
		expectedCount int
	}{
		{
			name:          "No filters",
			opts:          &StacksOptions{},
			expectedCount: 0,
		},
		{
			name: "With component filter",
			opts: &StacksOptions{
				Component: "vpc",
			},
			expectedCount: 0, // Component filter is handled by extraction logic
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := buildStackFilters(tc.opts)
			assert.Equal(t, tc.expectedCount, len(result))
		})
	}
}

// TestGetStackColumns tests column configuration logic.
func TestGetStackColumns(t *testing.T) {
	testCases := []struct {
		name         string
		atmosConfig  *schema.AtmosConfiguration
		columnsFlag  []string
		hasComponent bool
		expectLen    int
		expectName   string
	}{
		{
			name: "Default columns without component",
			atmosConfig: &schema.AtmosConfiguration{
				Stacks: schema.Stacks{
					List: schema.ListConfig{},
				},
			},
			columnsFlag:  []string{},
			hasComponent: false,
			expectLen:    1,
			expectName:   "Stack",
		},
		{
			name: "Default columns with component",
			atmosConfig: &schema.AtmosConfiguration{
				Stacks: schema.Stacks{
					List: schema.ListConfig{},
				},
			},
			columnsFlag:  []string{},
			hasComponent: true,
			expectLen:    2,
			expectName:   "Stack",
		},
		{
			name: "Columns from flag",
			atmosConfig: &schema.AtmosConfiguration{
				Stacks: schema.Stacks{
					List: schema.ListConfig{},
				},
			},
			columnsFlag:  []string{"stack", "component", "type"},
			hasComponent: false,
			expectLen:    3,
		},
		{
			name: "Columns from config",
			atmosConfig: &schema.AtmosConfiguration{
				Stacks: schema.Stacks{
					List: schema.ListConfig{
						Columns: []schema.ListColumnConfig{
							{Name: "Stack", Value: "{{ .stack }}"},
							{Name: "Component", Value: "{{ .component }}"},
						},
					},
				},
			},
			columnsFlag:  []string{},
			hasComponent: false,
			expectLen:    2,
			expectName:   "Stack",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := getStackColumns(tc.atmosConfig, tc.columnsFlag, tc.hasComponent)
			assert.Equal(t, tc.expectLen, len(result))

			if tc.expectName != "" && len(result) > 0 {
				assert.Equal(t, tc.expectName, result[0].Name)
			}
		})
	}
}

// TestResolveStacksEvalSections verifies the evaluation-scope filter derived from the resolved
// column set: default columns (`.stack`/`.component` only) need no section, a `.vars.X` column
// requires "vars", and an unresolvable column template (a catch-all `.raw`) falls back to nil
// (full eager evaluation) rather than under-computing what is required.
func TestResolveStacksEvalSections(t *testing.T) {
	baseConfig := &schema.AtmosConfiguration{Stacks: schema.Stacks{List: schema.ListConfig{}}}

	testCases := []struct {
		name        string
		atmosConfig *schema.AtmosConfiguration
		opts        *StacksOptions
		expectNil   bool
		expectExact []string
	}{
		{
			name:        "default columns without component require no section",
			atmosConfig: baseConfig,
			opts:        &StacksOptions{},
			expectExact: []string{},
		},
		{
			name:        "default columns with component require no section",
			atmosConfig: baseConfig,
			opts:        &StacksOptions{Component: "vpc"},
			expectExact: []string{},
		},
		{
			name:        "--columns referencing vars requires vars",
			atmosConfig: baseConfig,
			opts:        &StacksOptions{Columns: []string{"Stack={{ .stack }}", "Region={{ .vars.region }}"}},
			expectExact: []string{"vars"},
		},
		{
			name:        "--columns referencing raw falls back to nil",
			atmosConfig: baseConfig,
			opts:        &StacksOptions{Columns: []string{"Raw={{ .raw }}"}},
			expectNil:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := resolveStacksEvalSections(tc.atmosConfig, tc.opts)
			if tc.expectNil {
				assert.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			assert.ElementsMatch(t, tc.expectExact, result)
		})
	}
}

// TestPrepareStackSort tests sorter building.
func TestPrepareStackSort(t *testing.T) {
	testCases := []struct {
		name        string
		sortSpec    string
		expectLen   int
		expectError bool
	}{
		{
			name:      "Empty sort (default)",
			sortSpec:  "",
			expectLen: 0, // Default sorting happens before column extraction.
		},
		{
			name:      "Single sort field ascending",
			sortSpec:  "stack:asc",
			expectLen: 1,
		},
		{
			name:      "Single sort field descending",
			sortSpec:  "stack:desc",
			expectLen: 1,
		},
		{
			name:      "Multiple sort fields",
			sortSpec:  "component:asc,stack:desc",
			expectLen: 2,
		},
		{
			name:        "Invalid sort spec",
			sortSpec:    "invalid::spec",
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := prepareStackSort(nil, tc.sortSpec)

			if tc.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tc.expectLen, len(result))
			}
		})
	}
}

// TestColumnsCompletionForStacks tests tab completion for columns flag.
func TestColumnsCompletionForStacks(t *testing.T) {
	// This test verifies the function signature and basic behavior.
	// Full integration testing would require a valid atmos.yaml config.
	cmd := &cobra.Command{}
	args := []string{}
	toComplete := ""

	// Should return empty or error if config cannot be loaded.
	suggestions, directive := columnsCompletionForStacks(cmd, args, toComplete)

	// Function should return (even if empty) and directive should be NoFileComp.
	// Suggestions can be nil or empty when config is not available.
	_ = suggestions // May be nil or empty
	assert.Equal(t, cobra.ShellCompDirectiveNoFileComp, directive)
}

// TestListStacksWithOptions_ProvenanceValidation tests the provenance validation logic.
// Note: This test validates the early validation that runs before config loading.
// Only test cases with explicit format can be validated early (before config loading).
func TestListStacksWithOptions_ProvenanceValidation(t *testing.T) {
	tests := []struct {
		name          string
		format        string
		provenance    bool
		expectInvalid bool // true if we expect the provenance validation to fail
		skipReason    string
	}{
		{
			name:          "provenance with table format is invalid",
			format:        "table",
			provenance:    true,
			expectInvalid: true,
		},
		{
			name:          "provenance with json format is invalid",
			format:        "json",
			provenance:    true,
			expectInvalid: true,
		},
		{
			name:          "provenance without format is invalid",
			format:        "",
			provenance:    true,
			expectInvalid: true,
			skipReason:    "Empty format requires config loading to determine default, cannot test with nil cmd",
		},
		{
			name:          "provenance with tree format is valid",
			format:        "tree",
			provenance:    true,
			expectInvalid: false,
			skipReason:    "Valid provenance requires config loading to proceed, cannot test with nil cmd",
		},
		{
			name:          "no provenance with any format is valid",
			format:        "table",
			provenance:    false,
			expectInvalid: false,
			skipReason:    "No provenance requires config loading to proceed, cannot test with nil cmd",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skipReason != "" {
				t.Skip(tc.skipReason)
			}

			opts := &StacksOptions{
				Format:     tc.format,
				Provenance: tc.provenance,
			}

			err := listStacksWithOptions(nil, nil, opts)

			if tc.expectInvalid {
				require.Error(t, err, "Expected provenance validation error")
				assert.Contains(t, err.Error(), "--provenance")
			} else if err != nil {
				// We don't expect a provenance error, but other errors are acceptable.
				assert.NotContains(t, err.Error(), "--provenance", "Got unexpected provenance error")
			}
		})
	}
}

// TestStacksProcessTemplatesAndFunctionsFlags verifies that --process-templates
// and --process-functions are registered on the real `stacks` cobra command
// with the documented defaults (both true).
func TestStacksProcessTemplatesAndFunctionsFlags(t *testing.T) {
	processTemplatesFlag := stacksCmd.Flags().Lookup("process-templates")
	if processTemplatesFlag == nil {
		processTemplatesFlag = stacksCmd.PersistentFlags().Lookup("process-templates")
	}
	assert.NotNil(t, processTemplatesFlag, "process-templates flag should be registered on stacks command")
	if processTemplatesFlag != nil {
		assert.Equal(t, "true", processTemplatesFlag.DefValue)
	}

	processFunctionsFlag := stacksCmd.Flags().Lookup("process-functions")
	if processFunctionsFlag == nil {
		processFunctionsFlag = stacksCmd.PersistentFlags().Lookup("process-functions")
	}
	assert.NotNil(t, processFunctionsFlag, "process-functions flag should be registered on stacks command")
	if processFunctionsFlag != nil {
		assert.Equal(t, "true", processFunctionsFlag.DefValue)
	}
}

// TestApplyConfigDefaultedFormat covers stacks.list.format defaulting from atmos.yaml,
// including the tree-vs-columns conflict resolution: a config-defaulted "tree" steps
// aside when the caller also requested explicit --columns (tree has no rows/columns to
// select from), but an explicit --format=tree flag or a columns-less request keeps tree.
func TestApplyConfigDefaultedFormat(t *testing.T) {
	tests := []struct {
		name         string
		optsFormat   string
		configFormat string
		columns      []string
		want         string
	}{
		{
			name:         "no config default, format stays empty",
			optsFormat:   "",
			configFormat: "",
			want:         "",
		},
		{
			name:         "config default applied when flag unset",
			optsFormat:   "",
			configFormat: "table",
			want:         "table",
		},
		{
			name:         "explicit flag format wins over config default",
			optsFormat:   "json",
			configFormat: "tree",
			want:         "json",
		},
		{
			name:         "config-defaulted tree kept when no columns requested",
			optsFormat:   "",
			configFormat: "tree",
			columns:      nil,
			want:         "tree",
		},
		{
			name:         "config-defaulted tree steps aside for explicit columns",
			optsFormat:   "",
			configFormat: "tree",
			columns:      []string{"name"},
			want:         "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := &StacksOptions{Format: tt.optsFormat, Columns: tt.columns}
			applyConfigDefaultedFormat(opts, tt.configFormat)
			assert.Equal(t, tt.want, opts.Format)
		})
	}
}

func TestRenderStacksTableColumnOrdering(t *testing.T) {
	for _, tc := range []struct {
		name, column, sort, want, wantError string
	}{
		{name: "default", want: "Stack\ndev\nprod\n"},
		{name: "template alias", column: "Name={{ .stack }}", want: "Name\ndev\nprod\n"},
		{name: "field alias", column: "MyStack=stack", want: "MyStack\ndev\nprod\n"},
		{name: "stack omitted", column: "Component=component", want: "Component\nzeta\nalpha\n"},
		{name: "explicit alias", column: "Name=stack", sort: "Name:desc", want: "Name\nprod\ndev\n"},
		{name: "explicit missing header", column: "Name=stack", sort: "Stack:asc", wantError: `column "Stack" not found`},
		{name: "invalid order", column: "Name=stack", sort: "Name:invalid", wantError: "invalid sort order"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout := captureEditionsOutput(t)
			stacks := []map[string]any{
				{"stack": "prod", "component": "alpha"},
				{"stack": "dev", "component": "zeta"},
			}
			opts := &StacksOptions{Format: "csv", Sort: tc.sort}
			if tc.column != "" {
				opts.Columns = []string{tc.column}
			}
			err := renderStacksTable(&schema.AtmosConfiguration{}, stacks, opts)
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, stdout.String())
		})
	}
}

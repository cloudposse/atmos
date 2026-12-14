package list

import (
	"errors"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/list/column"
	"github.com/cloudposse/atmos/pkg/list/extract"
	"github.com/cloudposse/atmos/pkg/list/format"
	listSort "github.com/cloudposse/atmos/pkg/list/sort"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestParseAffectedColumnsFlag(t *testing.T) {
	tests := []struct {
		name           string
		columnsFlag    []string
		expectedLen    int
		expectedFirst  *column.Config
		expectDefaults bool
	}{
		{
			name:           "empty columns flag returns defaults",
			columnsFlag:    []string{},
			expectedLen:    len(tableAffectedColumns),
			expectDefaults: true,
		},
		{
			name:           "nil columns flag returns defaults",
			columnsFlag:    nil,
			expectedLen:    len(tableAffectedColumns),
			expectDefaults: true,
		},
		{
			name:        "single valid spec",
			columnsFlag: []string{"Component={{ .component }}"},
			expectedLen: 1,
			expectedFirst: &column.Config{
				Name:  "Component",
				Value: "{{ .component }}",
			},
		},
		{
			name:        "multiple valid specs",
			columnsFlag: []string{"Component={{ .component }}", "Stack={{ .stack }}"},
			expectedLen: 2,
			expectedFirst: &column.Config{
				Name:  "Component",
				Value: "{{ .component }}",
			},
		},
		{
			name:        "simple field name becomes a field column",
			columnsFlag: []string{"component"},
			expectedLen: 1,
			expectedFirst: &column.Config{
				Name:  "Component",
				Value: "{{ .component }}",
			},
		},
		{
			name:        "named column with bare field name wraps it in a template",
			columnsFlag: []string{"Where=stack"},
			expectedLen: 1,
			expectedFirst: &column.Config{
				Name:  "Where",
				Value: "{{ .stack }}",
			},
		},
		{
			name:           "blank spec is skipped",
			columnsFlag:    []string{"   "},
			expectedLen:    len(tableAffectedColumns),
			expectDefaults: true,
		},
		{
			name:           "empty name is skipped",
			columnsFlag:    []string{"={{ .value }}"},
			expectedLen:    len(tableAffectedColumns),
			expectDefaults: true,
		},
		{
			name:        "empty value renders the whole row",
			columnsFlag: []string{"Name="},
			expectedLen: 1,
			expectedFirst: &column.Config{
				Name:  "Name",
				Value: "{{ . }}",
			},
		},
		{
			name:        "mixed valid and invalid specs",
			columnsFlag: []string{"Valid={{ .val }}", "={{ .invalid }}", "Also Valid={{ .also }}"},
			expectedLen: 2,
			expectedFirst: &column.Config{
				Name:  "Valid",
				Value: "{{ .val }}",
			},
		},
		{
			name:        "spec with multiple equals signs uses first",
			columnsFlag: []string{"Name={{ .value }}=with=equals"},
			expectedLen: 1,
			expectedFirst: &column.Config{
				Name:  "Name",
				Value: "{{ .value }}=with=equals",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseAffectedColumnsFlag(tt.columnsFlag)
			require.NoError(t, err)
			assert.Len(t, result, tt.expectedLen)

			if tt.expectDefaults {
				assert.Equal(t, tableAffectedColumns, result)
			}

			if tt.expectedFirst != nil && len(result) > 0 {
				assert.Equal(t, tt.expectedFirst.Name, result[0].Name)
				assert.Equal(t, tt.expectedFirst.Value, result[0].Value)
			}
		})
	}
}

func TestSelectRemoteRef(t *testing.T) {
	tests := []struct {
		name     string
		sha      string
		ref      string
		expected string
	}{
		{
			name:     "SHA takes precedence over ref",
			sha:      "abc123",
			ref:      "refs/heads/main",
			expected: "abc123",
		},
		{
			name:     "ref used when SHA is empty",
			sha:      "",
			ref:      "refs/heads/main",
			expected: "refs/heads/main",
		},
		{
			name:     "default fallback when both empty",
			sha:      "",
			ref:      "",
			expected: "refs/remotes/origin/HEAD",
		},
		{
			name:     "SHA only",
			sha:      "deadbeef",
			ref:      "",
			expected: "deadbeef",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := selectRemoteRef(tt.sha, tt.ref)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestSetRefNames(t *testing.T) {
	tests := []struct {
		name           string
		repoPath       string
		sha            string
		ref            string
		localHead      *plumbing.Reference
		expectedLocal  string
		expectedRemote string
	}{
		{
			name:           "RepoPath sets local to HEAD and remote to path",
			repoPath:       "/path/to/repo",
			expectedLocal:  "HEAD",
			expectedRemote: "/path/to/repo",
		},
		{
			name:           "localHead not nil sets LocalRef from head",
			repoPath:       "",
			sha:            "",
			ref:            "refs/heads/main",
			localHead:      plumbing.NewReferenceFromStrings("refs/heads/feature", "abc123"),
			expectedLocal:  "refs/heads/feature",
			expectedRemote: "refs/heads/main",
		},
		{
			name:           "localHead nil leaves LocalRef empty",
			repoPath:       "",
			sha:            "deadbeef",
			ref:            "",
			localHead:      nil,
			expectedLocal:  "",
			expectedRemote: "deadbeef",
		},
		{
			name:           "fallback to default remote ref",
			repoPath:       "",
			sha:            "",
			ref:            "",
			localHead:      nil,
			expectedLocal:  "",
			expectedRemote: "refs/remotes/origin/HEAD",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := &affectedResult{}
			opts := &AffectedCommandOptions{
				RepoPath: tt.repoPath,
				SHA:      tt.sha,
				Ref:      tt.ref,
			}

			setRefNames(result, opts, tt.localHead)

			assert.Equal(t, tt.expectedLocal, result.LocalRef)
			assert.Equal(t, tt.expectedRemote, result.RemoteRef)
		})
	}
}

func TestBuildAffectedFilters(t *testing.T) {
	tests := []struct {
		name       string
		filterSpec string
		expectNil  bool
		expectLen  int
	}{
		{
			name:       "empty spec returns nil",
			filterSpec: "",
			expectNil:  true,
		},
		{
			name:       "valid spec with colon delimiter",
			filterSpec: "component:vpc",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "valid spec with equals delimiter",
			filterSpec: "stack=dev",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "invalid spec without delimiter returns nil",
			filterSpec: "invalidspec",
			expectNil:  true,
		},
		{
			name:       "delimiter at start returns nil",
			filterSpec: ":value",
			expectNil:  true,
		},
		{
			name:       "delimiter at end returns nil",
			filterSpec: "field:",
			expectNil:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAffectedFilters(tt.filterSpec)
			require.NoError(t, err)

			if tt.expectNil {
				assert.Nil(t, result)
			} else {
				assert.Len(t, result, tt.expectLen)
			}
		})
	}
}

func TestBuildAffectedSorters(t *testing.T) {
	columnsWithStackAndComponent := []column.Config{
		{Name: "Stack", Value: "{{ .stack }}"},
		{Name: "Component", Value: "{{ .component }}"},
	}

	columnsWithoutRequired := []column.Config{
		{Name: "Type", Value: "{{ .component_type }}"},
	}

	tests := []struct {
		name            string
		sortSpec        string
		columns         []column.Config
		expectNil       bool
		expectLen       int
		firstCol        string
		checkFirstOrder bool
		firstOrder      listSort.Order
	}{
		{
			name:            "empty spec with Stack and Component returns defaults",
			sortSpec:        "",
			columns:         columnsWithStackAndComponent,
			expectNil:       false,
			expectLen:       2,
			firstCol:        "Stack",
			checkFirstOrder: true,
			firstOrder:      listSort.Ascending,
		},
		{
			name:      "empty spec without required columns returns nil",
			sortSpec:  "",
			columns:   columnsWithoutRequired,
			expectNil: true,
		},
		{
			name:      "explicit sort spec delegates to ParseSortSpec",
			sortSpec:  "Component:asc",
			columns:   columnsWithStackAndComponent,
			expectNil: false,
			expectLen: 1,
			firstCol:  "Component",
		},
		{
			name:      "only Stack column returns nil",
			sortSpec:  "",
			columns:   []column.Config{{Name: "Stack", Value: "{{ .stack }}"}},
			expectNil: true,
		},
		{
			name:      "only Component column returns nil",
			sortSpec:  "",
			columns:   []column.Config{{Name: "Component", Value: "{{ .component }}"}},
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAffectedSorters(tt.sortSpec, tt.columns)
			require.NoError(t, err)

			if tt.expectNil {
				assert.Nil(t, result)
			} else {
				require.Len(t, result, tt.expectLen)
				assert.Equal(t, tt.firstCol, result[0].Column)
				if tt.checkFirstOrder {
					assert.Equal(t, tt.firstOrder, result[0].Order)
				}
			}
		})
	}
}

func TestGetAffectedColumns(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}

	tests := []struct {
		name        string
		columnsFlag []string
		formatFlag  string
		expected    []column.Config
	}{
		{
			name:        "columnsFlag provided returns parsed columns",
			columnsFlag: []string{"Custom={{ .custom }}"},
			formatFlag:  string(format.FormatTable),
			expected:    []column.Config{{Name: "Custom", Value: "{{ .custom }}"}},
		},
		{
			name:        "JSON format returns data columns",
			columnsFlag: nil,
			formatFlag:  string(format.FormatJSON),
			expected:    dataAffectedColumns,
		},
		{
			name:        "YAML format returns data columns",
			columnsFlag: nil,
			formatFlag:  string(format.FormatYAML),
			expected:    dataAffectedColumns,
		},
		{
			name:        "CSV format returns data columns",
			columnsFlag: nil,
			formatFlag:  string(format.FormatCSV),
			expected:    dataAffectedColumns,
		},
		{
			name:        "TSV format returns data columns",
			columnsFlag: nil,
			formatFlag:  string(format.FormatTSV),
			expected:    dataAffectedColumns,
		},
		{
			name:        "table format returns table columns",
			columnsFlag: nil,
			formatFlag:  string(format.FormatTable),
			expected:    tableAffectedColumns,
		},
		{
			name:        "empty format returns table columns",
			columnsFlag: nil,
			formatFlag:  "",
			expected:    tableAffectedColumns,
		},
		{
			name:        "invalid columnsFlag falls back to table defaults from parseAffectedColumnsFlag",
			columnsFlag: []string{"={{ .no_name }}"},
			formatFlag:  string(format.FormatJSON),
			expected:    tableAffectedColumns, // parseAffectedColumnsFlag returns defaults when parsing fails
		},
		{
			name:        "simple field names are honored",
			columnsFlag: []string{"component", "stack"},
			formatFlag:  string(format.FormatJSON),
			expected: []column.Config{
				{Name: "Component", Value: "{{ .component }}"},
				{Name: "Stack", Value: "{{ .stack }}"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getAffectedColumns(atmosConfig, tt.columnsFlag, tt.formatFlag)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestAffectedResult(t *testing.T) {
	t.Run("affectedResult struct fields", func(t *testing.T) {
		result := &affectedResult{
			Affected:     []schema.Affected{{Component: "vpc", Stack: "dev"}},
			LocalRef:     "refs/heads/feature",
			RemoteRef:    "refs/heads/main",
			RemoteRepoID: "repo-123",
		}

		assert.Len(t, result.Affected, 1)
		assert.Equal(t, "vpc", result.Affected[0].Component)
		assert.Equal(t, "refs/heads/feature", result.LocalRef)
		assert.Equal(t, "refs/heads/main", result.RemoteRef)
		assert.Equal(t, "repo-123", result.RemoteRepoID)
	})
}

func TestAffectedLogicResult(t *testing.T) {
	t.Run("affectedLogicResult struct fields", func(t *testing.T) {
		head := plumbing.NewReferenceFromStrings("refs/heads/main", "abc123")
		result := &affectedLogicResult{
			affected:     []schema.Affected{{Component: "eks", Stack: "prod"}},
			localHead:    head,
			remoteRepoID: "repo-456",
		}

		assert.Len(t, result.affected, 1)
		assert.Equal(t, "eks", result.affected[0].Component)
		assert.NotNil(t, result.localHead)
		assert.Equal(t, "repo-456", result.remoteRepoID)
	})
}

func TestTableAndDataAffectedColumns(t *testing.T) {
	t.Run("tableAffectedColumns has expected structure", func(t *testing.T) {
		assert.Len(t, tableAffectedColumns, 6)
		assert.Equal(t, " ", tableAffectedColumns[0].Name)
		assert.Equal(t, "Component", tableAffectedColumns[1].Name)
		assert.Equal(t, "Stack", tableAffectedColumns[2].Name)
		assert.Equal(t, "Type", tableAffectedColumns[3].Name)
		assert.Equal(t, "Affected", tableAffectedColumns[4].Name)
		assert.Equal(t, "File", tableAffectedColumns[5].Name)
	})

	t.Run("dataAffectedColumns has expected structure", func(t *testing.T) {
		assert.Len(t, dataAffectedColumns, 6)
		assert.Equal(t, "Status", dataAffectedColumns[0].Name)
		assert.Equal(t, "Component", dataAffectedColumns[1].Name)
		assert.Equal(t, "Stack", dataAffectedColumns[2].Name)
		assert.Equal(t, "Type", dataAffectedColumns[3].Name)
		assert.Equal(t, "Affected", dataAffectedColumns[4].Name)
		assert.Equal(t, "File", dataAffectedColumns[5].Name)
	})

	t.Run("data columns use status_text instead of status", func(t *testing.T) {
		assert.Contains(t, dataAffectedColumns[0].Value, "status_text")
		assert.Contains(t, tableAffectedColumns[0].Value, "status")
		assert.NotContains(t, tableAffectedColumns[0].Value, "status_text")
	})
}

func TestBuildAffectedFilters_EdgeCases(t *testing.T) {
	tests := []struct {
		name       string
		filterSpec string
		expectNil  bool
		expectLen  int
	}{
		{
			name:       "filter with multiple colons uses first",
			filterSpec: "component:vpc:extra",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter with spaces",
			filterSpec: "stack:dev stack",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter with special characters",
			filterSpec: "component:vpc-*",
			expectNil:  false,
			expectLen:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAffectedFilters(tt.filterSpec)
			require.NoError(t, err)

			if tt.expectNil {
				assert.Nil(t, result)
			} else {
				assert.Len(t, result, tt.expectLen)
			}
		})
	}
}

func TestBuildAffectedSorters_EdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		sortSpec  string
		columns   []column.Config
		expectNil bool
		expectLen int
	}{
		{
			name:      "descending sort",
			sortSpec:  "Stack:desc",
			columns:   []column.Config{{Name: "Stack", Value: "{{ .stack }}"}},
			expectNil: false,
			expectLen: 1,
		},
		{
			name:      "multiple sort columns",
			sortSpec:  "Stack:asc,Component:desc",
			columns:   []column.Config{{Name: "Stack", Value: "{{ .stack }}"}, {Name: "Component", Value: "{{ .component }}"}},
			expectNil: false,
			expectLen: 2,
		},
		{
			name:      "empty columns list",
			sortSpec:  "",
			columns:   []column.Config{},
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAffectedSorters(tt.sortSpec, tt.columns)
			require.NoError(t, err)

			if tt.expectNil {
				assert.Nil(t, result)
			} else {
				assert.Len(t, result, tt.expectLen)
			}
		})
	}
}

func TestParseAffectedColumnsFlag_EdgeCases(t *testing.T) {
	tests := []struct {
		name        string
		columnsFlag []string
		expectedLen int
	}{
		{
			name:        "column with complex template",
			columnsFlag: []string{"Status={{ if .enabled }}enabled{{ else }}disabled{{ end }}"},
			expectedLen: 1,
		},
		{
			name:        "column with dots in value",
			columnsFlag: []string{"Info={{ .component }}.{{ .stack }}"},
			expectedLen: 1,
		},
		{
			name:        "column with unicode",
			columnsFlag: []string{"状态={{ .status }}"},
			expectedLen: 1,
		},
		{
			name:        "all invalid columns return defaults",
			columnsFlag: []string{"=invalid1", "=invalid2", ""},
			expectedLen: len(tableAffectedColumns),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseAffectedColumnsFlag(tt.columnsFlag)
			require.NoError(t, err)
			assert.Len(t, result, tt.expectedLen)
		})
	}
}

func TestSelectRemoteRef_Precedence(t *testing.T) {
	// Test that SHA always takes precedence, then ref, then default.
	t.Run("SHA precedence is absolute", func(t *testing.T) {
		result := selectRemoteRef("sha123", "refs/heads/main")
		assert.Equal(t, "sha123", result)
	})

	t.Run("ref used when no SHA", func(t *testing.T) {
		result := selectRemoteRef("", "refs/heads/feature")
		assert.Equal(t, "refs/heads/feature", result)
	})

	t.Run("default when nothing provided", func(t *testing.T) {
		result := selectRemoteRef("", "")
		assert.Equal(t, "refs/remotes/origin/HEAD", result)
	})
}

func TestSetRefNames_Combinations(t *testing.T) {
	t.Run("RepoPath always overrides other settings", func(t *testing.T) {
		result := &affectedResult{}
		head := plumbing.NewReferenceFromStrings("refs/heads/feature", "abc123")
		opts := &AffectedCommandOptions{
			RepoPath: "/some/path",
			SHA:      "sha123",
			Ref:      "refs/heads/main",
		}

		setRefNames(result, opts, head)

		assert.Equal(t, "HEAD", result.LocalRef)
		assert.Equal(t, "/some/path", result.RemoteRef)
	})

	t.Run("SHA takes precedence over ref in remote", func(t *testing.T) {
		result := &affectedResult{}
		opts := &AffectedCommandOptions{
			SHA: "sha456",
			Ref: "refs/heads/main",
		}

		setRefNames(result, opts, nil)

		assert.Equal(t, "", result.LocalRef)
		assert.Equal(t, "sha456", result.RemoteRef)
	})
}

func TestAffectedCommandOptions(t *testing.T) {
	t.Run("AffectedCommandOptions struct initialization", func(t *testing.T) {
		opts := &AffectedCommandOptions{
			ColumnsFlag:       []string{"Col={{ .col }}"},
			FilterSpec:        "component:vpc",
			SortSpec:          "Stack:asc",
			Delimiter:         ",",
			Ref:               "refs/heads/main",
			SHA:               "abc123",
			RepoPath:          "/path/to/repo",
			SSHKeyPath:        "/path/to/key",
			SSHKeyPassword:    "secret",
			CloneTargetRef:    true,
			IncludeDependents: true,
			Stack:             "dev",
			ProcessTemplates:  true,
			ProcessFunctions:  true,
			Skip:              []string{"skip1", "skip2"},
			ExcludeLocked:     true,
		}

		assert.Equal(t, []string{"Col={{ .col }}"}, opts.ColumnsFlag)
		assert.Equal(t, "component:vpc", opts.FilterSpec)
		assert.Equal(t, "Stack:asc", opts.SortSpec)
		assert.Equal(t, ",", opts.Delimiter)
		assert.Equal(t, "refs/heads/main", opts.Ref)
		assert.Equal(t, "abc123", opts.SHA)
		assert.Equal(t, "/path/to/repo", opts.RepoPath)
		assert.Equal(t, "/path/to/key", opts.SSHKeyPath)
		assert.Equal(t, "secret", opts.SSHKeyPassword)
		assert.True(t, opts.CloneTargetRef)
		assert.True(t, opts.IncludeDependents)
		assert.Equal(t, "dev", opts.Stack)
		assert.True(t, opts.ProcessTemplates)
		assert.True(t, opts.ProcessFunctions)
		assert.Equal(t, []string{"skip1", "skip2"}, opts.Skip)
		assert.True(t, opts.ExcludeLocked)
	})
}

func TestAffectedResult_WithDeletedComponents(t *testing.T) {
	t.Run("affectedResult with deleted component", func(t *testing.T) {
		result := &affectedResult{
			Affected: []schema.Affected{
				{
					Component:    "prometheus",
					Stack:        "dev-us-east-1",
					Affected:     "deleted",
					Deleted:      true,
					DeletionType: "component",
				},
			},
			LocalRef:     "refs/heads/feature",
			RemoteRef:    "refs/heads/main",
			RemoteRepoID: "repo-123",
		}

		assert.Len(t, result.Affected, 1)
		assert.Equal(t, "prometheus", result.Affected[0].Component)
		assert.Equal(t, "deleted", result.Affected[0].Affected)
		assert.True(t, result.Affected[0].Deleted)
		assert.Equal(t, "component", result.Affected[0].DeletionType)
	})

	t.Run("affectedResult with deleted stack", func(t *testing.T) {
		result := &affectedResult{
			Affected: []schema.Affected{
				{
					Component:    "vpc",
					Stack:        "staging-us-west-2",
					Affected:     "deleted.stack",
					Deleted:      true,
					DeletionType: "stack",
				},
				{
					Component:    "eks",
					Stack:        "staging-us-west-2",
					Affected:     "deleted.stack",
					Deleted:      true,
					DeletionType: "stack",
				},
			},
			LocalRef:  "refs/heads/feature",
			RemoteRef: "refs/heads/main",
		}

		assert.Len(t, result.Affected, 2)
		for _, a := range result.Affected {
			assert.Equal(t, "staging-us-west-2", a.Stack)
			assert.Equal(t, "deleted.stack", a.Affected)
			assert.True(t, a.Deleted)
			assert.Equal(t, "stack", a.DeletionType)
		}
	})

	t.Run("affectedResult with mixed modified and deleted", func(t *testing.T) {
		result := &affectedResult{
			Affected: []schema.Affected{
				{
					Component:    "vpc",
					Stack:        "dev",
					Affected:     "component",
					Deleted:      false,
					DeletionType: "",
				},
				{
					Component:    "monitoring",
					Stack:        "dev",
					Affected:     "deleted",
					Deleted:      true,
					DeletionType: "component",
				},
			},
		}

		assert.Len(t, result.Affected, 2)
		// First is modified.
		assert.False(t, result.Affected[0].Deleted)
		assert.Empty(t, result.Affected[0].DeletionType)
		// Second is deleted.
		assert.True(t, result.Affected[1].Deleted)
		assert.Equal(t, "component", result.Affected[1].DeletionType)
	})
}

func TestParseAffectedColumnsFlag_DeletedFields(t *testing.T) {
	tests := []struct {
		name        string
		columnsFlag []string
		expectedLen int
		checkFirst  bool
		firstName   string
		firstValue  string
	}{
		{
			name:        "column with deleted field",
			columnsFlag: []string{"Deleted={{ .deleted }}"},
			expectedLen: 1,
			checkFirst:  true,
			firstName:   "Deleted",
			firstValue:  "{{ .deleted }}",
		},
		{
			name:        "column with deletion_type field",
			columnsFlag: []string{"DeletionType={{ .deletion_type }}"},
			expectedLen: 1,
			checkFirst:  true,
			firstName:   "DeletionType",
			firstValue:  "{{ .deletion_type }}",
		},
		{
			name:        "multiple columns including deleted fields",
			columnsFlag: []string{"Component={{ .component }}", "Deleted={{ .deleted }}", "Type={{ .deletion_type }}"},
			expectedLen: 3,
			checkFirst:  true,
			firstName:   "Component",
			firstValue:  "{{ .component }}",
		},
		{
			name:        "conditional column based on deleted status",
			columnsFlag: []string{"Status={{ if .deleted }}DELETED{{ else }}ACTIVE{{ end }}"},
			expectedLen: 1,
			checkFirst:  true,
			firstName:   "Status",
			firstValue:  "{{ if .deleted }}DELETED{{ else }}ACTIVE{{ end }}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseAffectedColumnsFlag(tt.columnsFlag)
			require.NoError(t, err)
			assert.Len(t, result, tt.expectedLen)

			if tt.checkFirst && len(result) > 0 {
				assert.Equal(t, tt.firstName, result[0].Name)
				assert.Equal(t, tt.firstValue, result[0].Value)
			}
		})
	}
}

func TestBuildAffectedFilters_DeletedFilter(t *testing.T) {
	tests := []struct {
		name       string
		filterSpec string
		expectNil  bool
		expectLen  int
	}{
		{
			name:       "filter by deleted true",
			filterSpec: "deleted:true",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter by deleted false",
			filterSpec: "deleted:false",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter by deletion_type component",
			filterSpec: "deletion_type:component",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter by deletion_type stack",
			filterSpec: "deletion_type:stack",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter by affected deleted",
			filterSpec: "affected:deleted",
			expectNil:  false,
			expectLen:  1,
		},
		{
			name:       "filter by affected deleted.stack",
			filterSpec: "affected:deleted.stack",
			expectNil:  false,
			expectLen:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAffectedFilters(tt.filterSpec)
			require.NoError(t, err)

			if tt.expectNil {
				assert.Nil(t, result)
			} else {
				assert.Len(t, result, tt.expectLen)
			}
		})
	}
}

func TestBuildAffectedSorters_DeletedSort(t *testing.T) {
	columnsWithDeleted := []column.Config{
		{Name: "Stack", Value: "{{ .stack }}"},
		{Name: "Component", Value: "{{ .component }}"},
		{Name: "Deleted", Value: "{{ .deleted }}"},
	}

	tests := []struct {
		name      string
		sortSpec  string
		columns   []column.Config
		expectNil bool
		expectLen int
		firstCol  string
	}{
		{
			name:      "sort by deleted ascending",
			sortSpec:  "Deleted:asc",
			columns:   columnsWithDeleted,
			expectNil: false,
			expectLen: 1,
			firstCol:  "Deleted",
		},
		{
			name:      "sort by deleted descending",
			sortSpec:  "Deleted:desc",
			columns:   columnsWithDeleted,
			expectNil: false,
			expectLen: 1,
			firstCol:  "Deleted",
		},
		{
			name:      "sort by deleted then component",
			sortSpec:  "Deleted:desc,Component:asc",
			columns:   columnsWithDeleted,
			expectNil: false,
			expectLen: 2,
			firstCol:  "Deleted",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildAffectedSorters(tt.sortSpec, tt.columns)
			require.NoError(t, err)

			if tt.expectNil {
				assert.Nil(t, result)
			} else {
				require.Len(t, result, tt.expectLen)
				assert.Equal(t, tt.firstCol, result[0].Column)
			}
		})
	}
}

// TestAffectedCommandOptions_IdentityName verifies the IdentityName field is preserved.
func TestAffectedCommandOptions_IdentityName(t *testing.T) {
	tests := []struct {
		name         string
		identityName string
	}{
		{name: "empty identity", identityName: ""},
		{name: "explicit identity", identityName: "admin-account"},
		{name: "disabled identity", identityName: "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := &AffectedCommandOptions{
				IdentityName: tt.identityName,
			}
			assert.Equal(t, tt.identityName, opts.IdentityName)
		})
	}
}

// TestAffectedCommandOptions_AffectedFilter verifies that the affected filter is built from tags, labels, and exclude-locked and rejects invalid labels.
func TestAffectedCommandOptions_AffectedFilter(t *testing.T) {
	t.Run("builds filter from tags, labels, and exclude-locked", func(t *testing.T) {
		opts := &AffectedCommandOptions{
			ExcludeLocked: true,
			Tags:          []string{"prod", "tier-1"},
			LabelsRaw:     "ci=auto,team:platform",
		}

		got, err := opts.affectedFilter()

		require.NoError(t, err)
		assert.True(t, got.ExcludeLocked)
		assert.Equal(t, []string{"prod", "tier-1"}, got.Tags)
		assert.Equal(t, map[string]string{"ci": "auto", "team": "platform"}, got.Labels)
	})

	t.Run("empty options yield an empty filter", func(t *testing.T) {
		got, err := (&AffectedCommandOptions{}).affectedFilter()

		require.NoError(t, err)
		assert.False(t, got.ExcludeLocked)
		assert.Empty(t, got.Tags)
		assert.Empty(t, got.Labels)
	})

	t.Run("malformed labels return an invalid flag error", func(t *testing.T) {
		_, err := (&AffectedCommandOptions{LabelsRaw: "no-separator"}).affectedFilter()

		require.ErrorIs(t, err, errUtils.ErrInvalidFlag)
	})
}

// TestAffectedCommandOptions_AffectedFilter_DefersSelectorsWithDependents verifies that selectors are deferred only when dependents are included.
func TestAffectedCommandOptions_AffectedFilter_DefersSelectorsWithDependents(t *testing.T) {
	tests := []struct {
		name string
		opts AffectedCommandOptions
		want bool
	}{
		{name: "dependents with tags defers", opts: AffectedCommandOptions{IncludeDependents: true, Tags: []string{"prod"}}, want: true},
		{name: "dependents with labels defers", opts: AffectedCommandOptions{IncludeDependents: true, LabelsRaw: "ci=auto"}, want: true},
		{name: "selectors without dependents apply immediately", opts: AffectedCommandOptions{Tags: []string{"prod"}, LabelsRaw: "ci=auto"}, want: false},
		{name: "dependents without selectors has nothing to defer", opts: AffectedCommandOptions{IncludeDependents: true, ExcludeLocked: true}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.opts.affectedFilter()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.DeferSelectors)
		})
	}
}

// TestResolveAffectedDependents verifies when affected dependents are resolved and how the options are passed to the finalizer.
func TestResolveAffectedDependents(t *testing.T) {
	// Compile-time sentinel so a rename of the dependents options fails the build here.
	_ = e.AffectedDependentsOptions{IncludeSettings: true, Flatten: true}

	stubFinalizer := func(t *testing.T, fn func(*schema.AtmosConfiguration, *[]schema.Affected, *e.AffectedDependentsOptions) error) {
		t.Helper()
		original := finalizeAffectedDependents
		finalizeAffectedDependents = fn
		t.Cleanup(func() { finalizeAffectedDependents = original })
	}

	t.Run("does nothing without --include-dependents", func(t *testing.T) {
		stubFinalizer(t, func(*schema.AtmosConfiguration, *[]schema.Affected, *e.AffectedDependentsOptions) error {
			t.Fatal("dependents must not be resolved without --include-dependents")
			return nil
		})
		affected := []schema.Affected{{Component: "vpc", Stack: "dev"}}

		require.NoError(t, resolveAffectedDependents(&schema.AtmosConfiguration{}, &AffectedCommandOptions{}, &affected, &dependentsRunContext{}))
		assert.Len(t, affected, 1)
	})

	t.Run("resolves dependents so the flattened rows appear", func(t *testing.T) {
		var got *e.AffectedDependentsOptions
		stubFinalizer(t, func(_ *schema.AtmosConfiguration, affected *[]schema.Affected, o *e.AffectedDependentsOptions) error {
			got = o
			(*affected)[0].Dependents = []schema.Dependent{{Component: "app", ComponentType: "terraform", Stack: "dev", StackSlug: "dev-app"}}
			return nil
		})
		opts := &AffectedCommandOptions{
			IncludeDependents: true,
			Stack:             "dev",
			ProcessTemplates:  true,
			ProcessFunctions:  true,
			Skip:              []string{"terraform.output"},
			Tags:              []string{"prod"},
			LabelsRaw:         "ci=auto",
		}
		affected := []schema.Affected{{Component: "vpc", ComponentType: "terraform", Stack: "dev", StackSlug: "dev-vpc", Affected: "stack.vars"}}

		require.NoError(t, resolveAffectedDependents(&schema.AtmosConfiguration{}, opts, &affected, &dependentsRunContext{AuthDisabled: true}))

		require.NotNil(t, got)
		assert.True(t, got.IncludeSettings)
		assert.True(t, got.ProcessTemplates)
		assert.True(t, got.ProcessYamlFunctions)
		assert.True(t, got.AuthDisabled)
		assert.False(t, got.Flatten)
		assert.Equal(t, "dev", got.OnlyInStack)
		assert.Equal(t, []string{"terraform.output"}, got.Skip)
		assert.Equal(t, []string{"prod"}, got.Filter.Tags)
		assert.Equal(t, map[string]string{"ci": "auto"}, got.Filter.Labels)

		// The renderer's flatten step now sees the dependents, so `list affected --include-dependents`
		// emits dependent rows after the affected row.
		rows := extract.Affected(affected, opts.IncludeDependents)
		require.Len(t, rows, 2)
		assert.Equal(t, "vpc", rows[0]["component"])
		assert.Equal(t, false, rows[0]["is_dependent"])
		assert.Equal(t, "app", rows[1]["component"])
		assert.Equal(t, true, rows[1]["is_dependent"])
		assert.Equal(t, "dependent", rows[1]["affected"])
	})

	t.Run("propagates a resolution error", func(t *testing.T) {
		wantErr := errors.New("boom")
		stubFinalizer(t, func(*schema.AtmosConfiguration, *[]schema.Affected, *e.AffectedDependentsOptions) error {
			return wantErr
		})
		affected := []schema.Affected{{Component: "vpc"}}

		err := resolveAffectedDependents(&schema.AtmosConfiguration{}, &AffectedCommandOptions{IncludeDependents: true}, &affected, &dependentsRunContext{})
		require.ErrorIs(t, err, wantErr)
	})

	t.Run("rejects malformed labels before resolving", func(t *testing.T) {
		stubFinalizer(t, func(*schema.AtmosConfiguration, *[]schema.Affected, *e.AffectedDependentsOptions) error {
			t.Fatal("must not resolve with an invalid selector")
			return nil
		})
		affected := []schema.Affected{{Component: "vpc"}}

		err := resolveAffectedDependents(&schema.AtmosConfiguration{}, &AffectedCommandOptions{IncludeDependents: true, LabelsRaw: "no-separator"}, &affected, &dependentsRunContext{})
		require.ErrorIs(t, err, errUtils.ErrInvalidFlag)
	})
}

// TestScopeAffectedToStackPattern verifies that a dependent promoted to a root entry while the
// dependents are resolved is dropped when its stack does not match the --stack pattern.
func TestScopeAffectedToStackPattern(t *testing.T) {
	original := finalizeAffectedDependents
	t.Cleanup(func() { finalizeAffectedDependents = original })
	finalizeAffectedDependents = func(_ *schema.AtmosConfiguration, affected *[]schema.Affected, _ *e.AffectedDependentsOptions) error {
		// Mimic the selector finalization: the root fails the deferred selectors, so its
		// dependents are promoted to root entries.
		*affected = []schema.Affected{
			{Component: "app", Stack: "plat-ue2-dev"},
			{Component: "worker", Stack: "plat-ue2-prod"},
		}
		return nil
	}

	affected := []schema.Affected{{Component: "vpc", Stack: "plat-ue2-prod"}}
	opts := &AffectedCommandOptions{IncludeDependents: true, Tags: []string{"deploy"}}

	got, err := scopeAffectedToStackPattern(&schema.AtmosConfiguration{}, opts, affected, "plat-*-prod", &dependentsRunContext{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "worker", got[0].Component)
	assert.Equal(t, "plat-ue2-prod", got[0].Stack)

	t.Run("an empty pattern keeps every promoted root", func(t *testing.T) {
		got, err := scopeAffectedToStackPattern(&schema.AtmosConfiguration{}, opts, affected, "", &dependentsRunContext{})
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, "app", got[0].Component)
		assert.Equal(t, "worker", got[1].Component)
	})
}

func TestParseAffectedColumnsFlag_LiteralVersusField(t *testing.T) {
	result, err := parseAffectedColumnsFlag([]string{"Reason=manual", "Where=stack", "Dep=settings.depends_on"})
	require.NoError(t, err)
	assert.Equal(t, []column.Config{
		{Name: "Reason", Value: "manual"},
		{Name: "Where", Value: "{{ .stack }}"},
		{Name: "Dep", Value: "{{ .settings.depends_on }}"},
	}, result)
}

// TestAffectedRowFieldsMatchExtractedRows guards the hand-maintained affectedRowFields list: it must
// name exactly the keys of the rows extract.Affected produces (affected and dependent rows), so a
// bare word in a named --columns spec resolves as a field whenever the row has it.
func TestAffectedRowFieldsMatchExtractedRows(t *testing.T) {
	rows := extract.Affected([]schema.Affected{{
		Component:  "vpc",
		Stack:      "dev",
		Dependents: []schema.Dependent{{Component: "eks", Stack: "dev"}},
	}}, true)
	require.Len(t, rows, 2, "one affected row and one flattened dependent row")

	keys := map[string]bool{}
	for _, row := range rows {
		for key := range row {
			keys[key] = true
		}
	}
	want := make([]string, 0, len(keys))
	for key := range keys {
		want = append(want, key)
	}

	assert.ElementsMatch(t, want, affectedRowFields)
}

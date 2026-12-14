package list

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/list/filter"
	"github.com/cloudposse/atmos/pkg/schema"
)

// applyFilters runs rows through filters in order, as the renderer does.
func applyFilters(t *testing.T, filters []filter.Filter, rows []map[string]any) []string {
	t.Helper()
	var data any = rows
	for _, f := range filters {
		var err error
		data, err = f.Apply(data)
		require.NoError(t, err)
	}
	result, ok := data.([]map[string]any)
	require.True(t, ok)
	names := make([]string, 0, len(result))
	for _, row := range result {
		names = append(names, row["component"].(string))
	}
	return names
}

// newComponentsTestCmd builds a fresh command carrying the components flags.
func newComponentsTestCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "components"}
	componentsParser.RegisterFlags(cmd)
	return cmd
}

func abstractTestRows() []map[string]any {
	return []map[string]any{
		{"component": "vpc", "type": "terraform", "component_type": "real", "locked": true},
		{"component": "vpc-defaults", "type": "terraform", "component_type": "abstract", "locked": false},
	}
}

// TestBuildComponentFilters_AbstractFlag verifies that --abstract includes abstract
// components even though --type defaults to "real", and that an explicit --type still wins.
func TestBuildComponentFilters_AbstractFlag(t *testing.T) {
	tests := []struct {
		name     string
		typ      string
		abstract bool
		want     []string
	}{
		{name: "default type hides abstract components", typ: componentTypeReal, want: []string{"vpc"}},
		{name: "--abstract with the default type includes abstract components", typ: componentTypeReal, abstract: true, want: []string{"vpc", "vpc-defaults"}},
		{name: "--abstract with an unset type includes abstract components", typ: "", abstract: true, want: []string{"vpc", "vpc-defaults"}},
		{name: "unset type without --abstract hides abstract components", typ: "", want: []string{"vpc"}},
		{name: "--type abstract shows only abstract components", typ: componentTypeAbstract, want: []string{"vpc-defaults"}},
		{name: "--type abstract with --abstract shows only abstract components", typ: componentTypeAbstract, abstract: true, want: []string{"vpc-defaults"}},
		{name: "--type all shows every component", typ: componentTypeAll, want: []string{"vpc", "vpc-defaults"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filters, err := buildComponentFilters(&ComponentsOptions{Type: tt.typ, Abstract: tt.abstract})
			require.NoError(t, err)
			assert.Equal(t, tt.want, applyFilters(t, filters, abstractTestRows()))
		})
	}
}

// TestParseComponentsOptions_AbstractAndQuery verifies the flag wiring for --abstract and --query.
func TestParseComponentsOptions_AbstractAndQuery(t *testing.T) {
	cmd := newComponentsTestCmd()
	setFlag(t, cmd, "abstract", "true")
	setFlag(t, cmd, "query", "select(.locked == true)")
	v := bindFlagsToViper(t, cmd, componentsParser)

	opts := parseComponentsOptions(cmd, v)

	assert.True(t, opts.Abstract)
	assert.Equal(t, componentTypeReal, opts.Type, "--type keeps its default; --abstract widens it when filters are built")
	assert.Equal(t, "select(.locked == true)", opts.Query)
}

// TestRenderComponents_Query verifies that --query selects rows and rejects value extraction.
func TestRenderComponents_Query(t *testing.T) {
	initTestIO(t)
	atmosConfig := &schema.AtmosConfiguration{}

	t.Run("select query renders", func(t *testing.T) {
		opts := &ComponentsOptions{Format: "json", Type: componentTypeAll, Query: "select(.locked == true)"}
		require.NoError(t, renderComponents(atmosConfig, opts, abstractTestRows()))
	})

	t.Run("value extraction is rejected", func(t *testing.T) {
		opts := &ComponentsOptions{Format: "json", Type: componentTypeAll, Query: ".component"}
		err := renderComponents(atmosConfig, opts, abstractTestRows())
		require.Error(t, err)
		assert.True(t, errors.Is(err, errUtils.ErrListQueryNotFilter), "got %v", err)
	})

	t.Run("empty query adds no filter", func(t *testing.T) {
		opts := &ComponentsOptions{Format: "json", Type: componentTypeAll, Query: ""}
		require.NoError(t, renderComponents(atmosConfig, opts, abstractTestRows()))
	})

	t.Run("whitespace-only query is rejected", func(t *testing.T) {
		opts := &ComponentsOptions{Format: "json", Type: componentTypeAll, Query: "   "}
		err := renderComponents(atmosConfig, opts, abstractTestRows())
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	})
}

// TestComponentsQueryFlagRegistered verifies --query/-q is registered on the real command.
func TestComponentsQueryFlagRegistered(t *testing.T) {
	queryFlag := componentsCmd.Flags().Lookup("query")
	require.NotNil(t, queryFlag)
	assert.Equal(t, "q", queryFlag.Shorthand)
	assert.Contains(t, queryFlag.Usage, "select(")
}

package filter

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestNormalizeSelectQuery(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "per-row select is unchanged", in: "select(.locked == true)", want: "select(.locked == true)"},
		{name: "surrounding whitespace is trimmed", in: "  select(.a)  ", want: "select(.a)"},
		{name: "wrapped list form", in: "[.[] | select(.locked == true)]", want: "select(.locked == true)"},
		{name: "unwrapped list form", in: ".[] | select(.type == \"terraform\")", want: "select(.type == \"terraform\")"},
		{name: "bare iterator becomes identity", in: ".[]", want: "."},
		{name: "wrapped bare iterator becomes identity", in: "[ .[] ]", want: "."},
		{name: "scalar extraction is kept", in: ".[].component", want: ".[].component"},
		{name: "array literal not starting with iterator is kept", in: "[.component]", want: "[.component]"},
		{name: "empty stays empty", in: "   ", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeSelectQuery(tt.in))
		})
	}
}

func selectTestRows() []map[string]any {
	return []map[string]any{
		{"component": "vpc", "type": "terraform", "locked": true, "stack_count": 3, "tags": []string{"network"}},
		{"component": "eks", "type": "terraform", "locked": false, "stack_count": 1, "tags": []string{"compute"}},
		{"component": "nginx", "type": "helmfile", "locked": false, "stack_count": 2},
	}
}

func componentNames(t *testing.T, result any) []string {
	t.Helper()
	rows, ok := result.([]map[string]any)
	require.True(t, ok, "result must be rows, got %T", result)
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row["component"].(string))
	}
	return names
}

func TestYQSelectFilter_SelectsRows(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{name: "select on boolean", query: "select(.locked == true)", want: []string{"vpc"}},
		{name: "list form selects the same rows", query: "[.[] | select(.locked == true)]", want: []string{"vpc"}},
		{name: "select on string", query: `select(.type == "terraform")`, want: []string{"vpc", "eks"}},
		{name: "select on number", query: "select(.stack_count > 1)", want: []string{"vpc", "nginx"}},
		{name: "boolean predicate result", query: `.type == "helmfile"`, want: []string{"nginx"}},
		{name: "no match returns no rows", query: `select(.component == "missing")`, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := NewYQSelectFilter(tt.query, &schema.AtmosConfiguration{})
			require.NoError(t, err)
			result, err := f.Apply(selectTestRows())
			require.NoError(t, err)
			assert.Equal(t, tt.want, componentNames(t, result))
		})
	}
}

func TestYQSelectFilter_RejectsValueExtraction(t *testing.T) {
	f, err := NewYQSelectFilter(".component", &schema.AtmosConfiguration{})
	require.NoError(t, err)
	_, err = f.Apply(selectTestRows())
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrListQueryNotFilter), "got %v", err)
}

func TestYQSelectFilter_Errors(t *testing.T) {
	t.Run("empty expression", func(t *testing.T) {
		_, err := NewYQSelectFilter("  ", nil)
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	})
	t.Run("invalid input type", func(t *testing.T) {
		f, err := NewYQSelectFilter("select(.a)", nil)
		require.NoError(t, err)
		_, err = f.Apply("not rows")
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	})
	t.Run("invalid expression", func(t *testing.T) {
		_, err := NewYQSelectFilter("select(", &schema.AtmosConfiguration{})
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	})
	t.Run("expression failing at evaluation", func(t *testing.T) {
		f, err := NewYQSelectFilter("error(\"boom\")", &schema.AtmosConfiguration{})
		require.NoError(t, err)
		_, err = f.Apply(selectTestRows())
		require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	})
}

func TestValidateSelectQuery(t *testing.T) {
	require.NoError(t, ValidateSelectQuery("select(.locked == true)"))
	require.NoError(t, ValidateSelectQuery("[.[] | select(.enabled)]"))
	require.ErrorIs(t, ValidateSelectQuery(""), errUtils.ErrInvalidConfig)
	require.ErrorIs(t, ValidateSelectQuery("select("), errUtils.ErrInvalidConfig)
	require.ErrorIs(t, ValidateSelectQuery("select("), errUtils.ErrYqEvaluation)

	_, err := NewYQSelectFilter("select(", nil)
	require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
}

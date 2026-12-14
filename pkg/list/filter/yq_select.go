package filter

import (
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosyq "github.com/cloudposse/atmos/internal/yq"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/utils"
)

// listIteratorPrefix is the yq prefix that iterates a list (`.[]`).
const listIteratorPrefix = ".[]"

// YQSelectFilter keeps the rows selected by a YQ expression such as
// `select(.locked == true)`. The expression is evaluated once per row against
// the row's own map, so it is written exactly as it would be for one element of
// the list. A row is kept when the expression returns the row (or any map) or
// `true`; it is dropped when the expression returns nothing, null or `false`.
// Any other result (a string, number or list) means the expression extracts
// values instead of selecting rows, which is reported as an error.
type YQSelectFilter struct {
	Expr        string
	AtmosConfig *schema.AtmosConfiguration
}

// NewYQSelectFilter creates a row-selecting filter from a query expression. The
// list form of the expression (`[.[] | select(...)]` or `.[] | select(...)`) is
// normalized to the per-row form (`select(...)`), so both spellings select the
// same rows. Returns an error if the expression is empty.
func NewYQSelectFilter(expr string, atmosConfig *schema.AtmosConfiguration) (*YQSelectFilter, error) {
	defer perf.Track(atmosConfig, "filter.NewYQSelectFilter")()

	if err := ValidateSelectQuery(expr); err != nil {
		return nil, err
	}
	normalized := NormalizeSelectQuery(expr)
	return &YQSelectFilter{Expr: normalized, AtmosConfig: atmosConfig}, nil
}

// ValidateSelectQuery checks that expr is a non-empty, syntactically valid query, without
// evaluating it against any row. A valid query that matches nothing is not an error here.
func ValidateSelectQuery(expr string) error {
	defer perf.Track(nil, "filter.ValidateSelectQuery")()

	normalized := NormalizeSelectQuery(expr)
	if normalized == "" {
		return fmt.Errorf("%w: yq query expression cannot be empty", errUtils.ErrInvalidConfig)
	}
	if err := atmosyq.ValidateExpression(normalized); err != nil {
		return fmt.Errorf("%w: query expression %q is invalid: %w", errUtils.ErrInvalidConfig, normalized, err)
	}
	return nil
}

// NormalizeSelectQuery rewrites the list form of a row-selecting query to the
// per-row form: `[.[] | X]` and `.[] | X` both become `X`, and a bare `.[]`
// becomes the identity `.`. Any other expression is returned trimmed and
// otherwise unchanged.
func NormalizeSelectQuery(expr string) string {
	defer perf.Track(nil, "filter.NormalizeSelectQuery")()

	query := strings.TrimSpace(expr)
	if strings.HasPrefix(query, "[") && strings.HasSuffix(query, "]") {
		inner := strings.TrimSpace(query[1 : len(query)-1])
		if strings.HasPrefix(inner, listIteratorPrefix) {
			query = inner
		}
	}
	if !strings.HasPrefix(query, listIteratorPrefix) {
		return query
	}
	rest := strings.TrimSpace(strings.TrimPrefix(query, listIteratorPrefix))
	switch {
	case rest == "":
		return "."
	case strings.HasPrefix(rest, "|"):
		return strings.TrimSpace(strings.TrimPrefix(rest, "|"))
	default:
		// Not an iterator followed by a pipe (for example `.[].component`):
		// keep the expression so the scalar result is reported clearly.
		return query
	}
}

// Apply evaluates the expression against each row and returns the selected rows.
func (f *YQSelectFilter) Apply(data interface{}) (interface{}, error) {
	defer perf.Track(f.AtmosConfig, "filter.YQSelectFilter.Apply")()

	items, ok := data.([]map[string]any)
	if !ok {
		return nil, fmt.Errorf(errFmtExpectedRows, errUtils.ErrInvalidConfig, data)
	}

	selected := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result, err := utils.EvaluateYqExpression(f.AtmosConfig, item, f.Expr)
		if err != nil {
			return nil, fmt.Errorf("%w: query expression %q failed: %w", errUtils.ErrInvalidConfig, f.Expr, err)
		}
		keep, err := f.rowSelected(result)
		if err != nil {
			return nil, err
		}
		if keep {
			selected = append(selected, item)
		}
	}
	return selected, nil
}

// rowSelected interprets one row's query result.
func (f *YQSelectFilter) rowSelected(result any) (bool, error) {
	switch v := result.(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	case map[string]any:
		return true, nil
	default:
		return false, errUtils.Build(errUtils.ErrListQueryNotFilter).
			WithExplanationf("The query `%s` returned `%v` instead of a component.", f.Expr, v).
			WithHint("Use `select(...)` to filter components, for example `select(.locked == true)`.").
			WithHint("Use `--columns` to choose which fields are shown, or `atmos describe component --query` to extract a value.").
			Err()
	}
}

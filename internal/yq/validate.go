package yq

import (
	"fmt"

	"github.com/mikefarah/yq/v4/pkg/yqlib"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// ValidateExpression parses a yq expression without evaluating it, so a syntax error is
// reported even when there is no data to evaluate the expression against.
func ValidateExpression(expression string) error {
	defer perf.Track(nil, "yq.ValidateExpression")()

	InitExpressionParser()
	if _, err := yqlib.ExpressionParser.ParseExpression(expression); err != nil {
		return fmt.Errorf("%w: invalid expression %q: %w", errUtils.ErrYqEvaluation, expression, err)
	}
	return nil
}

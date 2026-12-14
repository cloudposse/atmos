package yq

import (
	"github.com/mikefarah/yq/v4/pkg/yqlib"

	"github.com/cloudposse/atmos/pkg/perf"
)

// ValidateExpression parses a yq expression without evaluating it, so a syntax error is
// reported even when there is no data to evaluate the expression against.
func ValidateExpression(expression string) error {
	defer perf.Track(nil, "yq.ValidateExpression")()

	InitExpressionParser()
	_, err := yqlib.ExpressionParser.ParseExpression(expression)
	return err
}

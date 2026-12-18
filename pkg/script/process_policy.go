package script

import (
	"context"
	"errors"
	"regexp"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/retry"
)

func runProcessWithPolicy(ctx context.Context, runner process.Runner, call *ProcessCall) (ProcessOutput, error) {
	var last attempt
	var conditions []string
	if call.Policy.Retry != nil {
		conditions = call.Policy.Retry.Conditions
	}
	patterns, err := retry.CompileConditions(conditions)
	if err != nil {
		return ProcessOutput{}, serviceFailure(errUtils.ErrScriptInvalidArgument, err, "invalid retry conditions: %s", err)
	}
	err = call.Policy.Execute(ctx, func(attemptContext context.Context) error {
		var attemptError error
		last, attemptError = runProcessOnce(attemptContext, runner, call)
		return attemptError
	}, func(err error) bool {
		return shouldRetryProcess(call, &last, patterns, err)
	})
	return last.output, err
}

// shouldRetryProcess decides whether a failed attempt runs again. Cancellation and timeouts never
// retry. An expect mismatch retries whenever retry is set, regardless of its conditions: only the
// script knows that the command is safe to repeat, and setting retry says so. A failed exit
// retries when it was a normal non-zero exit whose output matches the retry conditions, if any.
func shouldRetryProcess(call *ProcessCall, last *attempt, patterns []*regexp.Regexp, err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, errUtils.ErrScriptProcessFailed) {
		return false
	}
	if last.mismatch {
		return call.Policy.Retry != nil
	}
	if !last.retryable {
		return false
	}
	return len(patterns) == 0 || retry.MatchesAny(patterns, last.output.Stdout+"\n"+last.output.Stderr)
}

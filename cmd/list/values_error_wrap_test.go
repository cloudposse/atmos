package list

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestErrFmtWrapErr_PreservesCauseExitCode verifies that wrapping a stack-processing
// error keeps the cause in the error chain, so a policy denial raised while evaluating
// YAML functions still exits with the policy-denied code instead of a generic failure.
func TestErrFmtWrapErr_PreservesCauseExitCode(t *testing.T) {
	denial := errUtils.Build(errUtils.ErrPolicyDenied).WithExitCode(errUtils.ExitCodePolicyDenied).Err()

	for _, sentinel := range []error{ErrDescribingStacks, ErrInitializingCLIConfig} {
		wrapped := fmt.Errorf(ErrFmtWrapErr, sentinel, denial)

		assert.ErrorIs(t, wrapped, sentinel)
		assert.ErrorIs(t, wrapped, errUtils.ErrPolicyDenied)
		assert.Equal(t, errUtils.ExitCodePolicyDenied, errUtils.GetExitCode(wrapped))
	}
}

// TestErrFmtWrapErr_PlainCauseKeepsDefaultExitCode is the negative path: a cause
// without an exit code still yields the generic failure code.
func TestErrFmtWrapErr_PlainCauseKeepsDefaultExitCode(t *testing.T) {
	wrapped := fmt.Errorf(ErrFmtWrapErr, ErrDescribingStacks, errUtils.ErrInvalidConfig)

	assert.ErrorIs(t, wrapped, errUtils.ErrInvalidConfig)
	assert.Equal(t, 1, errUtils.GetExitCode(wrapped))
}

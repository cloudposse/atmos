package exec

import (
	"fmt"
	"strings"
	"testing"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func hintsOf(err error) string {
	return strings.Join(cockroachErrors.GetAllHints(err), "\n")
}

// TestExplainRepositoryWideYAMLFunctionFailure_StrictModeHints is the guard for the
// `describe stacks` half of https://github.com/cloudposse/atmos/issues/2566 under
// `--error-mode=strict` (nil onWarning): the refused read must say how to scope, skip, or
// degrade it instead of surfacing a bare S3 error.
func TestExplainRepositoryWideYAMLFunctionFailure_StrictModeHints(t *testing.T) {
	p := &describeStacksProcessor{atmosConfig: &schema.AtmosConfiguration{}}
	cause := inaccessibleStateError()

	err := p.explainRepositoryWideYAMLFunctionFailure(cause, "global", "dev-pen")

	require.Error(t, err)
	require.ErrorIs(t, err, errUtils.ErrReadTerraformState, "enriching the error must not break errors.Is")
	require.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
	assert.Contains(t, err.Error(), "AccessDenied", "the underlying cause must still be visible")

	hints := hintsOf(err)
	assert.Contains(t, hints, "--error-mode=warn", "must name the override, since strict mode may come from atmos.yaml")
	assert.NotContains(t, hints, "Drop `--error-mode=strict`")
	assert.Contains(t, hints, "--stack dev-pen")
	assert.Contains(t, hints, "can still read another account's state", "the --stack hint must not overpromise")
	assert.Contains(t, hints, "--skip terraform.state")
	assert.Contains(t, hints, "--process-functions=false")
	assert.Contains(t, hints, "`global`")
	assert.NotContains(t, hints, "edition")
}

// TestExplainRepositoryWideYAMLFunctionFailure_EarlierEditionHints covers warn mode for a project
// pinned before the behavior change: the read was not degraded, and the fix is the edition pin,
// not dropping a strict flag the user never passed.
func TestExplainRepositoryWideYAMLFunctionFailure_EarlierEditionHints(t *testing.T) {
	p := &describeStacksProcessor{
		atmosConfig: &schema.AtmosConfiguration{Edition: editionBeforeInaccessibleStateDegradation},
		onWarning:   func(DegradationWarning) {},
	}

	hints := hintsOf(p.explainRepositoryWideYAMLFunctionFailure(inaccessibleStateError(), "global", "dev-pen"))

	assert.Contains(t, hints, "`edition` pin")
	assert.Contains(t, hints, "2026-12-02")
	assert.NotContains(t, hints, "--error-mode=warn")
	assert.Contains(t, hints, "--skip terraform.state")
}

// TestExplainRepositoryWideYAMLFunctionFailure_Untouched covers the cases that must get the
// error back unchanged, because none of the remedies apply.
func TestExplainRepositoryWideYAMLFunctionFailure_Untouched(t *testing.T) {
	unclassified := fmt.Errorf("%w: %w", errUtils.ErrReadTerraformState, errUtils.ErrGetObjectFromS3)
	tests := []struct {
		name string
		p    *describeStacksProcessor
		err  error
	}{
		{name: "scoped with --stack", p: &describeStacksProcessor{atmosConfig: &schema.AtmosConfiguration{}, filterByStack: "dev-pen"}, err: inaccessibleStateError()},
		{name: "not an access failure", p: &describeStacksProcessor{atmosConfig: &schema.AtmosConfiguration{}}, err: unclassified},
		{name: "manifest defect", p: &describeStacksProcessor{atmosConfig: &schema.AtmosConfiguration{}}, err: fmt.Errorf("%w: %w", errUtils.ErrReadTerraformState, errUtils.ErrStaticRemoteStateOutputMissing)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.p.explainRepositoryWideYAMLFunctionFailure(tt.err, "global", "dev-pen")
			assert.Same(t, tt.err, err)
			assert.Empty(t, cockroachErrors.GetAllHints(err))
		})
	}
}

func TestExplainRepositoryWideYAMLFunctionFailure_Nil(t *testing.T) {
	p := &describeStacksProcessor{atmosConfig: &schema.AtmosConfiguration{}}
	assert.NoError(t, p.explainRepositoryWideYAMLFunctionFailure(nil, "global", "dev-pen"))
}

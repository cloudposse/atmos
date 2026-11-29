package starlark

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/script"
)

func TestScriptErrorPassesHostRefusalThroughUnchanged(t *testing.T) {
	refusal := errUtils.Build(errUtils.ErrExperimentalDisabled).WithContext("command", "tool").Err()

	err := scriptError(context.Background(), &script.HostRefusal{Err: refusal}, "")

	require.ErrorIs(t, err, errUtils.ErrExperimentalDisabled)
	assert.NotErrorIs(t, err, errUtils.ErrStarlark, "a host refusal is not reported as a script failure")
	assert.Equal(t, refusal, err, "the refusal reaches the user exactly as the host built it")
}

func TestScriptErrorStillWrapsScriptFailures(t *testing.T) {
	err := scriptError(context.Background(), errUtils.ErrExperimentalDisabled, "")

	assert.ErrorIs(t, err, errUtils.ErrStarlark, "only a HostRefusal skips the script-failure wrapping")
}

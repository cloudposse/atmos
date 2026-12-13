package starlark

import (
	"context"
	"errors"
	"testing"

	"github.com/charmbracelet/x/ansi"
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

func TestScriptErrorKeepsDeferredFailuresWithHostRefusal(t *testing.T) {
	refusal := errUtils.Build(errUtils.ErrExperimentalDisabled).Err()
	errCleanup := errors.New("cleanup exploded")

	combined := combineDeferred(&script.HostRefusal{Err: refusal}, []error{errCleanup})
	err := scriptError(context.Background(), combined, "")

	require.ErrorIs(t, err, errUtils.ErrExperimentalDisabled, "the refusal stays the primary error")
	require.ErrorIs(t, err, errCleanup, "a failed cleanup is not lost")
	assert.NotErrorIs(t, err, errUtils.ErrStarlark, "still not reported as a script failure")
	assert.Contains(t, formatPlain(err), "Deferred calls also failed")
}

func TestScriptErrorKeepsBodyErrorWhenCleanupRefuses(t *testing.T) {
	errBody := errors.New("body failed")
	refusal := errUtils.Build(errUtils.ErrExperimentalDisabled).Err()

	combined := combineDeferred(errBody, []error{&script.HostRefusal{Err: refusal}})
	err := scriptError(context.Background(), combined, "")

	require.ErrorIs(t, err, errBody, "the body's error stays the primary failure")
	require.ErrorIs(t, err, errUtils.ErrExperimentalDisabled, "the cleanup refusal stays in the chain")
	assert.ErrorIs(t, err, errUtils.ErrStarlark, "reported as a script failure, not as the cleanup's refusal")
	assert.Contains(t, formatPlain(err), "body failed")
}

// formatPlain renders err as the user sees it, without color codes: CI runners report color support,
// and the formatter then styles each word separately.
func formatPlain(err error) string {
	return ansi.Strip(errUtils.Format(err, errUtils.DefaultFormatterConfig()))
}

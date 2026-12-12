package starlark

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/git/sandbox"
)

func TestInteractiveSandboxProgressKeepsSelectionAndCompletion(t *testing.T) {
	var opts sandbox.Options
	var printed, frames []string
	configureSandboxProgress(
		&opts,
		func(line string) { printed = append(printed, line) },
		func(line string) { frames = append(frames, line) },
	)
	require.True(t, opts.MeasureStagedCheckout)

	opts.OnStagedSelection([]string{"file.txt"})
	opts.OnProgress(sandbox.Progress{Phase: sandbox.StagedCheckoutPhase, Total: 4097, Completed: 1024})
	opts.OnProgress(sandbox.Progress{Phase: sandbox.StagedCheckoutPhase, Total: 4097, Completed: 4097})
	opts.OnProgress(sandbox.Progress{Phase: "Preserving file timestamps", Total: 4097, Completed: 4097})

	require.Len(t, frames, 3)
	require.Contains(t, frames[0], " · 1024/4097 tracked paths")
	require.Contains(t, frames[1], " · 4097/4097 tracked paths")
	require.Contains(t, frames[2], " · 4097/4097 files")
	partialFill := strings.Count(frames[0], "█")
	require.Positive(t, partialFill)
	require.Greater(t, strings.Count(frames[1], "█"), partialFill, "the checkout bar fills as batches succeed")
	require.Equal(t, []string{"Staged paths selected for checks: 1\n  \"file.txt\"", frames[1]}, printed)
}

func TestCapturedSandboxProgressPrintsEachPhaseOnce(t *testing.T) {
	var opts sandbox.Options
	var lines []string
	configureSandboxProgress(&opts, func(line string) { lines = append(lines, line) }, nil)
	require.False(t, opts.MeasureStagedCheckout)

	opts.OnStagedSelection([]string{"file.txt"})
	opts.OnProgress(sandbox.Progress{Phase: "Preparing staged snapshot · tracked paths: 4097"})
	opts.OnProgress(sandbox.Progress{Phase: "Preserving file timestamps", Total: 4097})
	opts.OnProgress(sandbox.Progress{Phase: "Preserving file timestamps", Total: 4097, Completed: 4097})
	require.Equal(t, []string{
		"Staged paths selected for checks: 1\n  \"file.txt\"",
		"Preparing staged snapshot · tracked paths: 4097",
		"Preserving file timestamps · 0/4097 files",
	}, lines)
}

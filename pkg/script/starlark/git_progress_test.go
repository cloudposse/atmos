package starlark

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.starlark.net/starlark"

	"github.com/cloudposse/atmos/pkg/git/sandbox"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/script"
)

func TestSandboxProgressMasksScopedStderr(t *testing.T) {
	const sentinel = "sandbox-output-sentinel-95a20"
	const unicodeSentinel = "λ-sandbox-output-sentinel-f47c1"
	initCIFormatter(t)
	iolib.ApplyMaskingConfig(&iolib.Config{DisableMasking: false})
	iolib.RegisterSecret(sentinel)
	iolib.RegisterSecret(unicodeSentinel)
	root := sandboxRepo(t)
	require.NoError(t, os.Rename(filepath.Join(root, "file.txt"), filepath.Join(root, sentinel+".txt")))
	require.NoError(t, os.WriteFile(filepath.Join(root, unicodeSentinel+".log"), []byte("staged\n"), 0o600))
	sandboxGit(t, root, "add", "-A")

	for _, prefix := range []string{"", "[checks] "} {
		t.Run("prefix="+prefix, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			s := &session{spec: script.Spec{Stdout: &stdout, Stderr: &stderr}}
			thread := &starlark.Thread{}
			if prefix != "" {
				thread.SetLocal(outputKey, s.newTaskOutput(prefix))
			}
			box, err := s.openSandbox(t.Context(), thread, sandbox.Options{Directory: root, Scope: "staged", Env: os.Environ()})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, box.Close()) })

			require.Empty(t, stdout.String())
			require.NotContains(t, stderr.String(), sentinel)
			require.NotContains(t, stderr.String(), unicodeSentinel)
			require.NotContains(t, stderr.String(), strconv.QuoteToASCII(unicodeSentinel+".log"))
			require.Contains(t, stderr.String(), prefix+"Staged paths selected for checks: 2\n")
			require.Contains(t, stderr.String(), prefix+"  \""+iolib.MaskReplacement+".txt\"\n")
			require.Contains(t, stderr.String(), prefix+"  \""+iolib.MaskReplacement+".log\"\n")
			require.Contains(t, stderr.String(), prefix+"Preparing staged snapshot · tracked paths: 2\n")
		})
	}
}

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

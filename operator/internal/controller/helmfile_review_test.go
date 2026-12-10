package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/startup"
	"github.com/stretchr/testify/require"
)

func TestHelmfileReviewDiagnostics(t *testing.T) {
	const actionEnv = "ATMOS_TEST_PREVIEW_ACTION"
	if action := os.Getenv(actionEnv); action != "" {
		require.Equal(t, "false", os.Getenv("ATMOS_SETTINGS_METRICS_ENABLED"))
		dir, err := os.Getwd()
		require.NoError(t, err)
		handle, err := startup.SetupLogger(&schema.AtmosConfiguration{Logs: schema.Logs{
			Level: "Debug", File: os.Getenv("ATMOS_LOGS_FILE"),
		}})
		require.NoError(t, err)
		log.Debug("Preparing Helmfile", "checkout", dir)
		require.NoError(t, handle.Close())
		if os.Getenv("ATMOS_TEST_PREVIEW_STDERR_FIRST") == "true" {
			fmt.Fprintln(os.Stderr, action)
			fmt.Fprintln(os.Stdout, "release diff")
		} else {
			fmt.Fprintln(os.Stdout, "release diff")
			fmt.Fprintln(os.Stderr, action)
		}
		return
	}
	executable, err := os.Executable()
	require.NoError(t, err)
	preview := func(action, stderrFirst string) string {
		dir := t.TempDir()
		r, _ := newNativeTestRunner(t, "helmfile")
		r.previewCommand = func(ctx context.Context, stdout, stderr io.Writer, _ ...string) error {
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestHelmfileReviewDiagnostics$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), actionEnv+"="+action, "ATMOS_TEST_PREVIEW_STDERR_FIRST="+stderrFirst, "ATMOS_LOGS_FILE=/dev/stderr")
			var diagnostics, actions bytes.Buffer
			cmd.Stdout, cmd.Stderr = stdout, io.MultiWriter(stderr, &actions)
			require.NoError(t, runPreviewCommand(cmd, &diagnostics))
			require.Contains(t, diagnostics.String(), filepath.Base(dir))
			require.Equal(t, action+"\n", actions.String())
			return nil
		}
		plan, err := r.nativePlan(t.Context(), "template")
		require.NoError(t, err)
		return plan.id
	}
	reviewed := preview("Secret changed (redacted)", "true")
	require.Equal(t, reviewed, preview("Secret changed (redacted)", "false"))
	require.NotEqual(t, reviewed, preview("Secret deleted (redacted)", "true"))
}

func TestPreviewCommandErrors(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	missing := exec.CommandContext(t.Context(), "atmos-missing-preview-command")
	err := runPreviewCommand(missing, io.Discard)
	require.ErrorIs(t, err, errUtils.ErrOperatorPreviewFailed)
	require.ErrorIs(t, err, exec.ErrNotFound)

	executable, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestHelmfileReviewDiagnostics$")
	cmd.Env = append(os.Environ(), "ATMOS_TEST_PREVIEW_ACTION=test")
	reader, writer := io.Pipe()
	require.NoError(t, reader.Close())
	defer writer.Close()
	err = runPreviewCommand(cmd, writer)
	require.ErrorIs(t, err, errUtils.ErrOperatorPreviewFailed)
	require.ErrorIs(t, err, io.ErrClosedPipe)
}

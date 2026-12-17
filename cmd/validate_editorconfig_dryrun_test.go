package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/data"
	iolib "github.com/cloudposse/atmos/pkg/io"
)

// TestPrintEditorConfigDryRun verifies the dry-run file list goes to stdout (the data channel),
// so it is shown at the default log level and can be piped.
func TestPrintEditorConfigDryRun(t *testing.T) {
	_ = NewTestKit(t)

	captured := &artifactsStreams{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(captured))
	require.NoError(t, err)
	data.InitWriter(ioCtx)
	t.Cleanup(data.Reset)

	require.NoError(t, printEditorConfigDryRun([]string{"README.md", "cmd/root.go"}))
	assert.Equal(t, "README.md\ncmd/root.go\n", captured.stdout.String())
	assert.Empty(t, captured.stderr.String())

	captured.stdout.Reset()
	require.NoError(t, printEditorConfigDryRun(nil))
	assert.Empty(t, captured.stdout.String(), "no files prints nothing")
}

// TestPrintEditorConfigDryRunWriteError verifies a failed write is returned.
func TestPrintEditorConfigDryRunWriteError(t *testing.T) {
	_ = NewTestKit(t)

	failing := &failingWriterStreams{err: assert.AnError}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(failing))
	require.NoError(t, err)
	data.InitWriter(ioCtx)
	t.Cleanup(data.Reset)

	require.Error(t, printEditorConfigDryRun([]string{"README.md"}))
}

package atmos

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExecuteBashCommandTool_DeniedCommandLaterInScriptDoesNotRun checks that a denied
// command is refused wherever it appears in the script, not only as the first word.
// Each case targets a file in its own temp dir, and the test asserts the file survives.
func TestExecuteBashCommandTool_DeniedCommandLaterInScriptDoesNotRun(t *testing.T) {
	t.Parallel()

	commands := []string{
		"true; rm keep.txt",
		"true && rm keep.txt",
		"echo keep.txt | xargs rm",
		"echo $(rm keep.txt)",
		"echo `rm keep.txt`",
		"/bin/rm keep.txt",
		"A=1 rm keep.txt",
		"'rm' keep.txt",
		"sh -c 'rm keep.txt'",
		"eval rm keep.txt",
		"env rm keep.txt",
	}

	for _, command := range commands {
		t.Run(command, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			keep := filepath.Join(base, "keep.txt")
			require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o600))

			tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: base})
			result, err := tool.Execute(context.Background(), map[string]interface{}{"command": command})

			require.NoError(t, err)
			assert.False(t, result.Success)
			assert.ErrorIs(t, result.Error, errUtils.ErrAICommandBlacklisted)
			assert.FileExists(t, keep, "the denied command must not run")
		})
	}
}

// TestExecuteBashCommandTool_WorkingDirOutsideBasePathIsRefused checks that working_dir
// cannot point outside the Atmos base path, directly, through .., or through a symlink.
func TestExecuteBashCommandTool_WorkingDirOutsideBasePathIsRefused(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	base := filepath.Join(root, "base")
	outside := filepath.Join(root, "outside")
	require.NoError(t, os.MkdirAll(base, 0o755))
	require.NoError(t, os.MkdirAll(outside, 0o755))

	cases := map[string]string{
		"absolute path outside": outside,
		"parent escape":         filepath.Join("..", "outside"),
	}
	if err := os.Symlink(outside, filepath.Join(base, "link")); err == nil {
		cases["symlink to outside"] = "link"
	} else {
		t.Logf("symlinks not available, skipping the symlink case: %v", err)
	}

	tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: base})
	for name, workingDir := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result, err := tool.Execute(context.Background(), map[string]interface{}{
				"command":     "echo ok",
				"working_dir": workingDir,
			})

			require.NoError(t, err)
			assert.False(t, result.Success)
			assert.ErrorIs(t, result.Error, errUtils.ErrAIWorkingDirOutsideBasePath)
			assert.Empty(t, result.Output, "the command must not run")
		})
	}
}

func TestExecuteBashCommandTool_WorkingDirInsideBasePathRuns(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping test that requires sh on Windows")
	}

	base := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(base, "sub"), 0o755))

	tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: base})
	result, err := tool.Execute(context.Background(), map[string]interface{}{
		"command":     "echo ok",
		"working_dir": "sub",
	})

	require.NoError(t, err)
	require.NoError(t, result.Error)
	assert.True(t, result.Success)
	assert.Contains(t, result.Output, "ok")
}

// TestExecuteBashCommandTool_CommandThatDoesNotStartHasNoExitCodeZero checks that a command
// that never started (its working directory does not exist) does not report exit code 0.
func TestExecuteBashCommandTool_CommandThatDoesNotStartHasNoExitCodeZero(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: base})
	result, err := tool.Execute(context.Background(), map[string]interface{}{
		"command":     "echo ok",
		"working_dir": "missing",
	})

	require.NoError(t, err)
	assert.False(t, result.Success)
	require.Error(t, result.Error)
	assert.NotContains(t, result.Error.Error(), "exit code 0")
	assert.Equal(t, -1, result.Data["exit_code"])
}

// TestExecuteBashCommandTool_ScriptReadDifferentlyByPOSIXShellDoesNotRun checks scripts that
// bash and a POSIX shell such as dash read differently. The command runs with sh -c, which
// is either, so the script is refused before it runs, and the target file survives.
func TestExecuteBashCommandTool_ScriptReadDifferentlyByPOSIXShellDoesNotRun(t *testing.T) {
	t.Parallel()

	for _, command := range []string{"echo &>/dev/null rm keep.txt", "((rm -f - keep.txt))"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			keep := filepath.Join(base, "keep.txt")
			require.NoError(t, os.WriteFile(keep, []byte("keep"), 0o600))

			tool := NewExecuteBashCommandTool(&schema.AtmosConfiguration{BasePath: base})
			result, err := tool.Execute(context.Background(), map[string]interface{}{"command": command})

			require.NoError(t, err)
			assert.False(t, result.Success)
			refused := errors.Is(result.Error, errUtils.ErrAICommandBlacklisted) ||
				errors.Is(result.Error, errUtils.ErrAICommandParseFailed)
			assert.True(t, refused, "the command must be refused before it runs, got: %v", result.Error)
			assert.FileExists(t, keep, "the command must not run")
		})
	}
}

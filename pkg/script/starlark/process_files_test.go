package starlark

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/script"
)

func TestExecEnvNoneUnsetsInheritedVariable(t *testing.T) {
	t.Parallel()
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		assert.NotContains(t, spec.Env, "PGPASSWORD=first")
		assert.NotContains(t, spec.Env, "PGPASSWORD=second")
		for _, entry := range spec.Env {
			assert.NotRegexp(t, `^PGPASSWORD=`, entry)
		}
		assert.Contains(t, spec.Env, "KEEP=1")
		assert.Contains(t, spec.Env, "ADDED=yes")
		return process.Result{Started: true}
	})
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		ProcessEnv: []string{"PGPASSWORD=first", "KEEP=1", "PGPASSWORD=second"},
		Source:     `exec.run(["psql"], env={"PGPASSWORD": None, "ADDED": "yes", "NEVER_SET": None})`,
	})
	require.NoError(t, err)

	for _, source := range []string{`exec.run(["tool"], env={"KEY": 1})`, `exec.run(["tool"], env={1: "value"})`} {
		_, err = runSource(t, source, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
		require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
		assert.Contains(t, err.Error(), "process env must contain strings or None")
	}
}

func TestExecStdoutFileReceivesStdout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, mode string
		want       os.FileMode
		existing   bool
	}{
		{"default mode", "", 0o600, false},
		{"explicit mode", ", mode=0o640", 0o640, false},
		{"existing file is truncated and tightened", "", 0o600, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dest := filepath.Join(t.TempDir(), "out.txt")
			if tc.existing {
				require.NoError(t, os.WriteFile(dest, []byte("old content that is longer"), 0o644))
				require.NoError(t, os.Chmod(dest, 0o644))
			}
			runner := NewMockRunner(gomock.NewController(t))
			runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
				_, isFile := spec.Streams.Stdout.(*os.File)
				assert.True(t, isFile, "stdout must be the file itself, without a Go copy")
				_, _ = io.WriteString(spec.Streams.Stdout, "payload")
				_, _ = io.WriteString(spec.Streams.Stderr, "diagnostic")
				return process.Result{Started: true}
			})
			result, err := runSource(t, fmt.Sprintf(`r = exec.run(["tool"], stdout_file=%q, output="capture"%s)
output = [r.stdout, r.stderr]`, dest, tc.mode), WithProcessRunner(runner))
			require.NoError(t, err)
			assert.JSONEq(t, `["","diagnostic"]`, result.Value)
			content, err := os.ReadFile(dest)
			require.NoError(t, err)
			assert.Equal(t, "payload", string(content))
			if runtime.GOOS != "windows" {
				info, err := os.Stat(dest)
				require.NoError(t, err)
				assert.Equal(t, tc.want, info.Mode().Perm())
			}
		})
	}
}

func TestExecStdoutFileReopenedOnRetry(t *testing.T) {
	t.Parallel()
	dest := filepath.Join(t.TempDir(), "out.txt")
	runner := NewMockRunner(gomock.NewController(t))
	attempt := 0
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		attempt++
		if attempt == 1 {
			_, _ = io.WriteString(spec.Streams.Stdout, "first attempt, partial output")
			return process.Result{Started: true, ExitCode: 1}
		}
		_, _ = io.WriteString(spec.Streams.Stdout, "second")
		return process.Result{Started: true}
	})
	_, err := runSource(t, fmt.Sprintf(`exec.run(["tool"], stdout_file=%q, mode=0o400, retry={"max_attempts": 2, "initial_delay": "0s"})`, dest), WithProcessRunner(runner))
	require.NoError(t, err)
	content, err := os.ReadFile(dest)
	require.NoError(t, err)
	assert.Equal(t, "second", string(content))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dest)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o400), info.Mode().Perm())
	}
}

func TestExecStdoutFileRefusesLinksAndDirectories(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "link.txt")
	destinations := map[string]string{"directory": dir}
	if err := os.Symlink(target, link); err == nil {
		destinations["symlink"] = link
	} else {
		t.Logf("symbolic links unavailable: %v", err)
	}
	// The subtests run sequentially, so the target check below runs after every rejected call.
	for name, dest := range destinations {
		t.Run(name, func(t *testing.T) {
			// The runner has no expectations: the command must not start.
			_, err := runSource(t, fmt.Sprintf(`exec.run(["tool"], stdout_file=%q)`, dest), WithProcessRunner(NewMockRunner(gomock.NewController(t))))
			require.ErrorIs(t, err, errUtils.ErrProcessFileInvalid)
			assert.Contains(t, err.Error(), "stdout_file")
		})
	}
	content, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(content))
}

func TestExecStdinFileReplayedOnRetry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "input.txt"), []byte("file input"), 0o600))
	runner := NewMockRunner(gomock.NewController(t))
	attempt := 0
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).Times(2).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		input, err := io.ReadAll(spec.Streams.Stdin)
		require.NoError(t, err)
		assert.Equal(t, "file input", string(input))
		attempt++
		if attempt == 1 {
			return process.Result{Started: true, ExitCode: 1}
		}
		return process.Result{Started: true}
	})
	// A relative stdin_file resolves against the working directory, like fs paths.
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		WorkingDirectory: dir,
		Source:           `exec.run(["tool"], stdin_file="input.txt", retry={"max_attempts": 2, "initial_delay": "0s"})`,
	})
	require.NoError(t, err)
}

func TestExecFileArgumentValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	input := filepath.Join(dir, "input.txt")
	require.NoError(t, os.WriteFile(input, []byte("x"), 0o600))
	dest := filepath.Join(dir, "out.txt")
	for _, tc := range []struct {
		name, source string
		want         error
		message      string
	}{
		{"mode without stdout_file", `exec.run(["tool"], mode=0o600)`, errUtils.ErrStarlarkInvalidArgument, "mode applies to stdout_file"},
		{"mode out of range", fmt.Sprintf(`exec.run(["tool"], stdout_file=%q, mode=0o1000)`, dest), errUtils.ErrStarlarkInvalidArgument, "mode must be an integer"},
		{"negative mode", fmt.Sprintf(`exec.run(["tool"], stdout_file=%q, mode=-1)`, dest), errUtils.ErrStarlarkInvalidArgument, "mode must be an integer"},
		{"mode not an integer", fmt.Sprintf(`exec.run(["tool"], stdout_file=%q, mode="0600")`, dest), errUtils.ErrStarlarkInvalidArgument, "mode must be an integer"},
		{"stdin with stdin_file", fmt.Sprintf(`exec.run(["tool"], stdin="x", stdin_file=%q)`, input), errUtils.ErrStarlarkInvalidArgument, "mutually exclusive"},
		{"missing stdin_file", fmt.Sprintf(`exec.run(["tool"], stdin_file=%q)`, filepath.Join(dir, "missing")), errUtils.ErrProcessFileInvalid, "stdin_file"},
		{"directory stdin_file", fmt.Sprintf(`exec.run(["tool"], stdin_file=%q)`, dir), errUtils.ErrProcessFileInvalid, "is a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := runSource(t, tc.source, WithProcessRunner(NewMockRunner(gomock.NewController(t))))
			require.ErrorIs(t, err, tc.want)
			assert.Contains(t, err.Error(), tc.message)
		})
	}
}

func TestComponentExecAcceptsStdoutFile(t *testing.T) {
	t.Parallel()
	dest := filepath.Join(t.TempDir(), "out.txt")
	runner := NewMockRunner(gomock.NewController(t))
	runner.EXPECT().Run(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, spec process.TaskSpec) process.Result {
		_, _ = io.WriteString(spec.Streams.Stdout, "component output")
		return process.Result{Started: true}
	})
	_, err := New(WithProcessRunner(runner)).Execute(t.Context(), script.Spec{
		Hook: &script.HookContext{Component: &script.Component{
			ComponentRef: script.ComponentRef{Name: "api", Stack: "dev", Type: "terraform"}, Path: t.TempDir(), Config: map[string]any{},
		}},
		Source: fmt.Sprintf(`ctx.component.exec(["tool"], stdout_file=%q)`, dest),
	})
	require.NoError(t, err)
	content, err := os.ReadFile(dest)
	require.NoError(t, err)
	assert.Equal(t, "component output", string(content))
}

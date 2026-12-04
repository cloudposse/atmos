package starlark

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/script"
)

func runWhich(t *testing.T, source string, processEnv []string) (script.Result, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return New().Execute(ctx, script.Spec{Name: "test.star", Source: source, WorkingDirectory: t.TempDir(), ProcessEnv: processEnv})
}

func TestExecWhichResolvesAgainstTheProcessEnvironment(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	require.NoError(t, err)
	// The test binary is the one executable that exists on every platform.
	env := []string{"PATH=" + filepath.Dir(exe), "PATHEXT=" + os.Getenv("PATHEXT")}

	result, err := runWhich(t, `output = exec.which("`+filepath.ToSlash(filepath.Base(exe))+`")`, env)
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(exe), filepath.Clean(result.Value))

	// Only the script's PATH is searched, never the test process's own.
	result, err = runWhich(t, `output = exec.which("`+filepath.ToSlash(filepath.Base(exe))+`") == None`, []string{"PATH=" + t.TempDir()})
	require.NoError(t, err)
	assert.Equal(t, "true", result.Value)

	result, err = runWhich(t, `output = exec.which("atmos-which-missing-tool") == None`, env)
	require.NoError(t, err)
	assert.Equal(t, "true", result.Value)
}

func TestExecWhichValidation(t *testing.T) {
	t.Parallel()
	_, err := runWhich(t, `exec.which("")`, nil)
	require.ErrorIs(t, err, errUtils.ErrStarlarkInvalidArgument)
	for _, source := range []string{`exec.which()`, `exec.which(1)`, `exec.which("a", "b", "c")`, `exec.which("a", path=1)`} {
		_, err := runWhich(t, source, nil)
		require.ErrorIs(t, err, errUtils.ErrStarlark, source)
	}
}

func TestExecWhichSearchesAnExplicitPath(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	require.NoError(t, err)
	name := filepath.ToSlash(filepath.Base(exe))
	// The script's own PATH lacks the test binary; the explicit path list supplies it.
	env := []string{"PATH=" + t.TempDir(), "PATHEXT=" + os.Getenv("PATHEXT")}
	list := filepath.ToSlash(t.TempDir() + string(os.PathListSeparator) + filepath.Dir(exe))

	result, err := runWhich(t, `output = exec.which("`+name+`", path = "`+list+`")`, env)
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(exe), filepath.Clean(result.Value))

	// An explicit path replaces the script's PATH instead of extending it.
	result, err = runWhich(t, `output = exec.which("`+name+`", path = "`+filepath.ToSlash(t.TempDir())+`") == None`,
		[]string{"PATH=" + filepath.Dir(exe), "PATHEXT=" + os.Getenv("PATHEXT")})
	require.NoError(t, err)
	assert.Equal(t, "true", result.Value)

	// path=None keeps the script's own PATH.
	result, err = runWhich(t, `output = exec.which("`+name+`", path = None)`, []string{"PATH=" + filepath.Dir(exe), "PATHEXT=" + os.Getenv("PATHEXT")})
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(exe), filepath.Clean(result.Value))
}

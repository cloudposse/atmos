package starlark

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/script"
)

func TestUISpinCaptured(t *testing.T) {
	t.Parallel()
	out, status, err := executeWithStreams(t, `
def poll():
    print("called")
    return "ready"

print(ui.spin("outer", lambda: ui.spin("inner", poll)))
`)
	require.NoError(t, err)
	require.Equal(t, "called\nready\n", out)
	require.Empty(t, status)
}

func TestUISpinFailure(t *testing.T) {
	t.Parallel()
	out, status, err := executeWithStreams(t, `
def poll():
    print("called")
    fail("timed out")

ui.spin("waiting", poll)
`)
	require.ErrorContains(t, err, "timed out")
	require.Equal(t, "called\n", out)
	require.Empty(t, status)
}

func TestUISpinInterrupt(t *testing.T) {
	installInterruptHarness(t)
	var out, status bytes.Buffer
	s := newSession(t.Context(), New(), &script.Spec{
		Name: "test.star", WorkingDirectory: t.TempDir(), Stdout: &out, Stderr: &status,
		Source: `
defer(lambda: print("cleanup"))
ui.spin("waiting", terminal_interrupt)
print("unreachable")
`,
	})
	s.globals["terminal_interrupt"] = starlark.NewBuiltin("terminal_interrupt", func(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
		s.interrupt.request()
		return nil, s.ctx.Err()
	})
	_, err := s.execute(t.Context())
	require.ErrorIs(t, err, errUtils.ErrScriptInterrupted)
	var exitErr errUtils.ExitCodeError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 130, exitErr.Code)
	require.Equal(t, "cleanup\n", out.String())
}

package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
)

// runCustomCommandSteps runs a custom command through the dependency runner, which returns the
// command's real error instead of exiting the test process.
func runCustomCommandSteps(t *testing.T, steps schema.Tasks) error {
	t.Helper()
	config := schema.Command{Name: "background-probe", Steps: steps}
	parent := &cobra.Command{Use: "atmos"}
	require.NoError(t, processCustomCommands(schema.AtmosConfiguration{BasePath: t.TempDir()}, []schema.Command{config}, parent))
	runner := adapters.CustomCommandRunner(parent, func(*cobra.Command) bool { return true })
	return runner(t.Context(), taskgraph.Ref{Name: config.Name})
}

func TestCustomCommandRejectsWorkflowOnlyStepFields(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		step        schema.Task
	}{
		{"background true", "background: true", schema.Task{Name: "server", Type: "shell", Command: "echo up", BackgroundAsync: true}},
		{"ready", "ready", schema.Task{Name: "server", Type: "shell", Command: "echo up", Ready: &schema.StepReady{Output: []string{"up"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = NewTestKit(t)
			marker := filepath.Join(t.TempDir(), "ran")
			first := schema.Task{Name: "first", Type: "shell", Command: `echo ran > "$MARKER"`, Env: map[string]string{"MARKER": marker}}
			err := runCustomCommandSteps(t, schema.Tasks{first, tc.step})
			require.ErrorIs(t, err, errUtils.ErrCustomCommandStepUnsupported)
			// CI runners advertise color and the formatter wraps lines, so compare plain, single-spaced text.
			formatted := strings.Join(strings.Fields(ansi.Strip(errUtils.Format(err, errUtils.DefaultFormatterConfig()))), " ")
			assert.Contains(t, formatted, "step server sets "+tc.field)
			assert.Contains(t, formatted, "supported in workflows")
			assert.NoFileExists(t, marker, "no step runs when validation fails")
		})
	}
}

func TestCustomCommandAllowsBackgroundColor(t *testing.T) {
	_ = NewTestKit(t)
	marker := filepath.Join(t.TempDir(), "ran")
	step := schema.Task{Name: "styled", Type: "shell", Command: `echo ran > "$MARKER"`, Env: map[string]string{"MARKER": marker}, Background: "blue"}
	require.NoError(t, runCustomCommandSteps(t, schema.Tasks{step}))
	assert.FileExists(t, marker)
}

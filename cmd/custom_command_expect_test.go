package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
)

// runExpectCustomCommand runs a one-step custom command through the dependency runner, which
// returns the command's real error instead of exiting the test process.
func runExpectCustomCommand(t *testing.T, step *schema.Task) error {
	t.Helper()
	config := schema.Command{Name: "expect-probe", Steps: schema.Tasks{*step}}
	parent := &cobra.Command{Use: "atmos"}
	require.NoError(t, processCustomCommands(schema.AtmosConfiguration{BasePath: t.TempDir()}, []schema.Command{config}, parent))
	runner := adapters.CustomCommandRunner(parent, func(*cobra.Command) bool { return true })
	return runner(t.Context(), taskgraph.Ref{Name: config.Name})
}

func expectProbeTask(counter, name string, expectSpec *schema.Expect, retry *schema.RetryConfig) *schema.Task {
	return &schema.Task{
		Name: name,
		Type: "shell",
		Command: `echo attempt >> "$EXPECT_COUNTER"; n=0; while read -r _; do n=$((n+1)); done < "$EXPECT_COUNTER"; ` +
			`echo "try-$n"`,
		Env:    map[string]string{"EXPECT_COUNTER": counter},
		Expect: expectSpec,
		Retry:  retry,
	}
}

func TestCustomCommandShellStepExpect(t *testing.T) {
	maxAttempts := 4
	delay := time.Millisecond
	retry := &schema.RetryConfig{MaxAttempts: &maxAttempts, InitialDelay: &delay, BackoffStrategy: schema.BackoffConstant}

	for _, name := range []string{"probe", ""} {
		t.Run("named "+name, func(t *testing.T) {
			t.Run("a mismatch without retry fails after one attempt", func(t *testing.T) {
				_ = NewTestKit(t)
				counter := filepath.Join(t.TempDir(), "count")
				err := runExpectCustomCommand(t, expectProbeTask(counter, name, &schema.Expect{Stdout: []string{"^try-3$"}}, nil))
				require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
				assert.Equal(t, 1, countAttempts(t, counter))
			})

			t.Run("a mismatch with retry polls until it matches", func(t *testing.T) {
				_ = NewTestKit(t)
				counter := filepath.Join(t.TempDir(), "count")
				require.NoError(t, runExpectCustomCommand(t, expectProbeTask(counter, name, &schema.Expect{Stdout: []string{"^try-3$"}}, retry)))
				assert.Equal(t, 3, countAttempts(t, counter))
			})
		})
	}

	t.Run("http criteria fail before the command runs", func(t *testing.T) {
		_ = NewTestKit(t)
		counter := filepath.Join(t.TempDir(), "count")
		err := runExpectCustomCommand(t, expectProbeTask(counter, "probe", &schema.Expect{Status: []int{200}}, nil))
		require.ErrorIs(t, err, errUtils.ErrExpectFieldUnsupported)
		assert.NoFileExists(t, counter)
	})
}

func countAttempts(t *testing.T, counter string) int {
	t.Helper()
	data, err := os.ReadFile(counter)
	require.NoError(t, err)
	return strings.Count(string(data), "attempt")
}

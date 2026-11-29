package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// workflowExpectStep builds a shell step that counts its attempts in a file and prints try-N.
func workflowExpectStep(t *testing.T, counter string, expectSpec *schema.Expect, retry *schema.RetryConfig) *schema.WorkflowStep {
	t.Helper()
	return &schema.WorkflowStep{
		Name: "probe",
		Type: "shell",
		Command: `echo attempt >> "$EXPECT_COUNTER"; n=0; while read -r _; do n=$((n+1)); done < "$EXPECT_COUNTER"; ` +
			`echo "try-$n"`,
		Env:    map[string]string{"EXPECT_COUNTER": counter},
		Expect: expectSpec,
		Retry:  retry,
	}
}

func runExpectWorkflow(t *testing.T, step *schema.WorkflowStep) error {
	t.Helper()
	return runExpectWorkflowMode(t, step, false)
}

func runExpectWorkflowMode(t *testing.T, step *schema.WorkflowStep, dryRun bool) error {
	t.Helper()
	ResetStepExecutorState()
	t.Cleanup(ResetStepExecutorState)
	tmpDir := t.TempDir()
	return ExecuteWorkflow(
		schema.AtmosConfiguration{BasePath: tmpDir},
		"expect",
		filepath.Join(tmpDir, "workflow.yaml"),
		&schema.WorkflowDefinition{Steps: []schema.WorkflowStep{*step}},
		dryRun, "", "", "",
	)
}

func expectAttempts(t *testing.T, counter string) int {
	t.Helper()
	data, err := os.ReadFile(counter)
	require.NoError(t, err)
	return strings.Count(string(data), "attempt")
}

func TestWorkflowShellStepExpect(t *testing.T) {
	maxAttempts := 4
	delay := time.Millisecond
	retry := &schema.RetryConfig{MaxAttempts: &maxAttempts, InitialDelay: &delay, BackoffStrategy: schema.BackoffConstant}

	t.Run("matching output passes on the first attempt", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		require.NoError(t, runExpectWorkflow(t, workflowExpectStep(t, counter, &schema.Expect{Stdout: []string{"^try-1$"}}, nil)))
		assert.Equal(t, 1, expectAttempts(t, counter))
	})

	t.Run("a mismatch without retry fails after one attempt", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		err := runExpectWorkflow(t, workflowExpectStep(t, counter, &schema.Expect{Stdout: []string{"^try-3$"}}, nil))
		require.ErrorIs(t, err, errUtils.ErrExpectationNotMet)
		assert.Equal(t, 1, expectAttempts(t, counter))
	})

	t.Run("a mismatch with retry polls until it matches", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		require.NoError(t, runExpectWorkflow(t, workflowExpectStep(t, counter, &schema.Expect{Output: []string{"^try-3$"}}, retry)))
		assert.Equal(t, 3, expectAttempts(t, counter))
		result, ok := stepExecutorState.GetResult("probe")
		require.True(t, ok)
		assert.Contains(t, result.Metadata["stdout"], "try-3")
	})

	t.Run("retry conditions do not gate an expect mismatch", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		gated := *retry
		gated.Conditions = []string{"never-matches"}
		require.NoError(t, runExpectWorkflow(t, workflowExpectStep(t, counter, &schema.Expect{Stdout: []string{"^try-2$"}}, &gated)))
		assert.Equal(t, 2, expectAttempts(t, counter))
	})

	t.Run("an invalid pattern fails before the command runs", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		err := runExpectWorkflow(t, workflowExpectStep(t, counter, &schema.Expect{Stdout: []string{"("}}, retry))
		require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern)
		assert.NoFileExists(t, counter)
	})

	t.Run("dry run skips the expect check because nothing runs", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		require.NoError(t, runExpectWorkflowMode(t, workflowExpectStep(t, counter, &schema.Expect{Stdout: []string{"^try-1$"}}, retry), true))
		assert.NoFileExists(t, counter, "a dry run does not run the command")
	})

	t.Run("dry run still rejects an invalid pattern", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		err := runExpectWorkflowMode(t, workflowExpectStep(t, counter, &schema.Expect{Stdout: []string{"("}}, nil), true)
		require.ErrorIs(t, err, errUtils.ErrExpectInvalidPattern)
	})

	t.Run("http criteria on a shell step fail before the command runs", func(t *testing.T) {
		counter := filepath.Join(t.TempDir(), "count")
		err := runExpectWorkflow(t, workflowExpectStep(t, counter, &schema.Expect{Status: []int{200}}, nil))
		require.ErrorIs(t, err, errUtils.ErrExpectFieldUnsupported)
		assert.NoFileExists(t, counter)
	})
}

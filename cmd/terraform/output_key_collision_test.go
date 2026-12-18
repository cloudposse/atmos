package terraform

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	tfoutput "github.com/cloudposse/atmos/pkg/terraform/output"
)

// setOutputViperKeys sets the viper keys executeOutputWithFormat reads and restores the originals afterwards, so the
// test neither leaks state to nor inherits it from sibling tests.
func setOutputViperKeys(t *testing.T, values map[string]any) {
	t.Helper()
	v := viper.GetViper()
	for _, key := range []string{"output-file", "skip-init", "uppercase", "flatten"} {
		original := v.Get(key)
		t.Cleanup(func() { v.Set(key, original) })
		v.Set(key, values[key])
	}
}

// stubComponentOutputs makes outputGetComponentOutputs return outputs for the duration of the test.
func stubComponentOutputs(t *testing.T, outputs map[string]any) {
	t.Helper()
	original := outputGetComponentOutputs
	t.Cleanup(func() { outputGetComponentOutputs = original })
	outputGetComponentOutputs = func(*schema.AtmosConfiguration, string, string, bool, *schema.AuthContext, any) (map[string]any, error) {
		return outputs, nil
	}
}

// TestExecuteOutputWithFormat_KeyCollisionWritesNothing verifies that `atmos terraform output --output-file` fails
// without creating or appending to the file when --flatten or --uppercase maps two outputs to the same name (#3812).
func TestExecuteOutputWithFormat_KeyCollisionWritesNothing(t *testing.T) {
	tests := []struct {
		name    string
		outputs map[string]any
		flatten bool
		upper   bool
		wantMsg string
	}{
		{
			name:    "uppercase",
			outputs: map[string]any{"port": float64(80), "PORT": float64(443)},
			upper:   true,
			wantMsg: `"PORT" and "port" both become "PORT"`,
		},
		{
			name:    "flatten",
			outputs: map[string]any{"db": map[string]any{"host": "a"}, "db_host": "b"},
			flatten: true,
			wantMsg: `"db.host" and "db_host" both become "db_host"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initOutputTestIO(t)
			outputFile := filepath.Join(t.TempDir(), "outputs.env")
			setOutputViperKeys(t, map[string]any{
				"output-file": outputFile, "skip-init": true, "uppercase": tt.upper, "flatten": tt.flatten,
			})
			stubComponentOutputs(t, tt.outputs)

			err := executeOutputWithFormat(&schema.AtmosConfiguration{},
				&schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "dev"}, nil, "env")

			require.ErrorIs(t, err, errUtils.ErrOutputKeyCollision)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.NoFileExists(t, outputFile)
		})
	}

	t.Run("distinct names still write the file", func(t *testing.T) {
		initOutputTestIO(t)
		outputFile := filepath.Join(t.TempDir(), "outputs.env")
		setOutputViperKeys(t, map[string]any{
			"output-file": outputFile, "skip-init": true, "uppercase": true, "flatten": true,
		})
		stubComponentOutputs(t, map[string]any{"db": map[string]any{"host": "a"}, "port": float64(80)})

		err := executeOutputWithFormat(&schema.AtmosConfiguration{},
			&schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "dev"}, nil, "env")

		require.NoError(t, err)
		content, err := os.ReadFile(outputFile)
		require.NoError(t, err)
		assert.Equal(t, "DB_HOST=a\nPORT=80\n", string(content))
	})
}

// TestExecuteGitHubOutput_KeyCollisionLeavesFileUnchanged verifies that the github format fails before appending to
// $GITHUB_OUTPUT, so earlier step outputs in the file are not followed by a partial set.
func TestExecuteGitHubOutput_KeyCollisionLeavesFileUnchanged(t *testing.T) {
	outputFile := filepath.Join(t.TempDir(), "github_output")
	require.NoError(t, os.WriteFile(outputFile, []byte("earlier=value\n"), 0o600))

	err := executeGitHubOutput(map[string]any{"port": float64(80), "PORT": float64(443)}, outputFile, "",
		tfoutput.FormatOptions{Uppercase: true})

	require.ErrorIs(t, err, errUtils.ErrOutputKeyCollision)
	content, readErr := os.ReadFile(outputFile)
	require.NoError(t, readErr)
	assert.Equal(t, "earlier=value\n", string(content))
}

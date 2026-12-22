package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExecute_HelpTopicOnEarlyDispatchedCommands verifies that `--help=<topic>` works
// for commands dispatched before configuration loading (doctor and policy
// inspection). The help footer advertises `--help=all`, so it must not be parsed as
// a boolean value by Cobra.
func TestExecute_HelpTopicOnEarlyDispatchedCommands(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "doctor", args: []string{"doctor", "--help=all"}},
		{name: "doctor usage topic", args: []string{"doctor", "--help=usage"}},
		{name: "policy", args: []string{"policy", "--help=all"}},
		{name: "policy check", args: []string{"policy", "check", "--help=all"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = NewTestKit(t)
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, ".cache"))
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
			t.Setenv("ATMOS_TELEMETRY_ENABLED", "false")
			require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte("base_path: .\n"), 0o600))
			t.Chdir(dir)

			originalArgs := os.Args
			t.Cleanup(func() {
				os.Args = originalArgs
				currentHelpTopic = helpTopicRequest{valid: true}
			})
			os.Args = append([]string{"atmos"}, tt.args...)
			RootCmd.SetArgs(nil)

			err := Execute()
			require.NoError(t, err)
			assert.True(t, currentHelpTopic.explicit, "the help topic should be recorded")
			assert.True(t, currentHelpTopic.valid)
		})
	}
}

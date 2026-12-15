package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPreprocessNoOptDefValFlags_ProfileNamedLikeCommand covers a profile whose name matches a
// root command (ci): "--profile ci <command>" must select the profile, while a bare --profile
// before the ci command itself keeps the command reading.
func TestPreprocessNoOptDefValFlags_ProfileNamedLikeCommand(t *testing.T) {
	// Preconditions: the commands this test relies on are registered on the root command.
	require.NotNil(t, findRootCommand("ci"), "ci command must be registered")
	require.NotNil(t, findRootCommand("terraform"), "terraform command must be registered")
	require.NotNil(t, findRootCommand("version"), "version command must be registered")

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "profile named ci before terraform", args: []string{"--profile", "ci", "terraform", "plan", "vpc"}, want: []string{"--profile=ci", "terraform", "plan", "vpc"}},
		{name: "profile named ci before version", args: []string{"--profile", "ci", "version"}, want: []string{"--profile=ci", "version"}},
		{name: "profile named ci before the ci command", args: []string{"--profile", "ci", "ci", "status"}, want: []string{"--profile=ci", "ci", "status"}},
		{name: "bare profile before a ci subcommand keeps the ci command", args: []string{"--profile", "ci", "status"}, want: []string{"--profile", "ci", "status"}},
		{name: "bare profile before a runnable command keeps the command", args: []string{"--profile", "version", "terraform"}, want: []string{"--profile", "version", "terraform"}},
		{name: "non-command profile still folds", args: []string{"--profile", "dev", "terraform", "plan"}, want: []string{"--profile=dev", "terraform", "plan"}},
		{name: "equals form is unchanged", args: []string{"--profile=ci", "terraform", "plan"}, want: []string{"--profile=ci", "terraform", "plan"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, preprocessNoOptDefValFlags(tt.args))
		})
	}
}

func TestRootCommandNameIsFlagValue(t *testing.T) {
	assert.True(t, rootCommandNameIsFlagValue("ci", "terraform"), "terraform is not a ci subcommand")
	assert.False(t, rootCommandNameIsFlagValue("ci", "status"), "status is not a root command")
	assert.False(t, rootCommandNameIsFlagValue("ci", "cache"), "cache is a ci subcommand")
	assert.False(t, rootCommandNameIsFlagValue("version", "terraform"), "version runs on its own")
	assert.False(t, rootCommandNameIsFlagValue("not-a-command", "terraform"), "unknown candidates are not commands")
}

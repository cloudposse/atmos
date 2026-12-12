package adapters

import (
	"context"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/taskgraph"
)

// TestCustomCommandRunner_RestoresFlagStateAfterDispatch verifies that a dependency dispatch
// leaves no flag value or Changed bit behind. A later invocation of the same command, such as a
// parent's default-subcommand dispatch, reads Changed to decide whether the flag's `env`
// variable still applies; a leftover Changed bit from the dependency's override would make it
// skip the variable and reuse the dependency's value.
func TestCustomCommandRunner_RestoresFlagStateAfterDispatch(t *testing.T) {
	root := newFakeRoot()
	var observed string

	target := markCustom(&cobra.Command{Use: "deploy"})
	target.PersistentFlags().String("target", "dev", "")
	target.PersistentFlags().StringSlice("tags", []string{"a"}, "")
	target.Run = func(cmd *cobra.Command, _ []string) {
		observed, _ = cmd.PersistentFlags().GetString("target")
	}
	root.AddCommand(target)

	runner := CustomCommandRunner(root, isCustomForTest)
	require.NoError(t, runner(context.Background(), taskgraph.Ref{
		Kind: taskgraph.KindCommand, Name: "deploy",
		Flags: map[string]string{"target": "test", "tags": "x,y"},
	}))
	require.Equal(t, "test", observed, "the dispatch itself must see its override")

	flag := target.PersistentFlags().Lookup("target")
	require.Equal(t, "dev", flag.Value.String())
	require.False(t, flag.Changed, "the dependency's override must not look like a command-line override afterwards")

	tags, err := target.PersistentFlags().GetStringSlice("tags")
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, tags)
	require.False(t, target.PersistentFlags().Lookup("tags").Changed)
}

// TestCustomCommandRunner_PreservesActiveInvocationOverride verifies that a flag the active
// invocation set before the dispatch (a genuine command-line or environment override) keeps its
// value and Changed bit once the dependency dispatch of the same command returns.
func TestCustomCommandRunner_PreservesActiveInvocationOverride(t *testing.T) {
	root := newFakeRoot()
	var observed string

	target := markCustom(&cobra.Command{Use: "deploy"})
	target.PersistentFlags().String("target", "dev", "")
	target.Run = func(cmd *cobra.Command, _ []string) {
		observed, _ = cmd.PersistentFlags().GetString("target")
	}
	root.AddCommand(target)
	require.NoError(t, target.PersistentFlags().Set("target", "cli"))

	runner := CustomCommandRunner(root, isCustomForTest)
	require.NoError(t, runner(context.Background(), taskgraph.Ref{
		Kind: taskgraph.KindCommand, Name: "deploy", Flags: map[string]string{"target": "test"},
	}))
	require.Equal(t, "test", observed)

	flag := target.PersistentFlags().Lookup("target")
	require.Equal(t, "cli", flag.Value.String())
	require.True(t, flag.Changed)
}

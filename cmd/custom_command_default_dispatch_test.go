package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
)

// dependencyContext returns a context like the one dependency dispatch gives a command.
func dependencyContext(t *testing.T) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "holder"}
	ctx, _ := adapters.WithDependencyErrorSink(adapters.WithDependenciesResolved(t.Context()))
	cmd.SetContext(ctx)
	return cmd
}

func TestDefaultPathSkipsRequiredArgumentCount(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := defaultChildPromptCommands()
	commands[0].Arguments = []schema.CommandArgument{{Name: "target", Required: true}}
	parent := registerMetadataTestCommands(t, commands, "pr-default")

	assert.NoError(t, parent.Args(parent, nil), "without arguments the command dispatches to its default subcommand")
	assert.NoError(t, parent.Args(parent, []string{"x"}))
	assert.Error(t, parent.Args(parent, []string{"x", "y"}), "supplied arguments are still checked")
}

func TestDefaultSubcommandResolvesItsOwnDependencies(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := defaultChildPromptCommands()
	parent := registerMetadataTestCommands(t, commands, "pr-default")
	child := findSubcommand(parent, "app")
	require.NotNil(t, child)
	resetCustomFlags(parent)
	resetCustomFlags(child)
	t.Setenv("PRD_TIER", "web")

	var resolved, inRun bool
	origRun := child.Run
	child.Run = func(c *cobra.Command, _ []string) {
		resolved = adapters.DependenciesAlreadyResolved(c)
		inRun = adapters.InDependencyRun(c)
	}
	t.Cleanup(func() { child.Run = origRun })

	parent.SetContext(dependencyContext(t).Context())
	require.True(t, runDefaultSubcommand(parent, &commands[0]))
	assert.False(t, resolved, "the graph expanded only the parent's dependencies, so the child resolves its own")
	assert.True(t, inRun, "the child still reports into the parent's dependency sink")
}

func TestEmptyDefaultSubcommandReportsToDependencySink(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := []schema.Command{{
		Name: "pr-empty", Default: "hollow",
		Commands: []schema.Command{{Name: "hollow"}},
	}}
	parent := registerMetadataTestCommands(t, commands, "pr-empty")
	parent.SetContext(dependencyContext(t).Context())

	require.True(t, runDefaultSubcommand(parent, &commands[0]))
	var empty emptyCustomCommandError
	assert.ErrorAs(t, adapters.DependencyError(parent), &empty, "the failure reaches the dispatcher instead of exiting")
}

func TestDefaultSubcommandAdmissionDenialReportsToDependencySink(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := defaultChildPromptCommands()
	parent := registerMetadataTestCommands(t, commands, "pr-default")
	child := findSubcommand(parent, "app")
	require.NotNil(t, child)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "command.yaml"), []byte(`apiVersion: atmos/v1
kind: Policy
metadata: {name: dependency}
spec:
  policies:
    deny-command:
      on: command
      action: deny
      rule: "true"
`), 0o600))
	t.Setenv("ATMOS_POLICY_DIR", dir)
	restore, err := admission.BeginInvocation()
	require.NoError(t, err)
	t.Cleanup(restore)

	ran := false
	child.Run = func(*cobra.Command, []string) { ran = true }
	parent.SetContext(dependencyContext(t).Context())
	require.True(t, runDefaultSubcommand(parent, &commands[0]))
	assert.ErrorIs(t, adapters.DependencyError(parent), errUtils.ErrPolicyDenied)
	assert.False(t, ran)
}

func TestDefaultSubcommandWaitsForDirectDispatch(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := defaultChildPromptCommands()
	parent := registerMetadataTestCommands(t, commands, "pr-default")
	child := findSubcommand(parent, "app")
	require.NotNil(t, child)
	resetCustomFlags(parent)
	resetCustomFlags(child)
	t.Setenv("PRD_TIER", "web")
	origRun := child.Run
	child.Run = func(*cobra.Command, []string) {}
	t.Cleanup(func() { child.Run = origRun })
	parent.SetContext(dependencyContext(t).Context())

	unlock := adapters.LockCommand(child)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runDefaultSubcommand(parent, &commands[0])
	}()
	select {
	case <-done:
		unlock()
		t.Fatal("the default dispatch ran while a direct dispatch of the child held its lock")
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the default dispatch did not run after the lock was released")
	}
}

// TestRepeatedDefaultDispatchReportsCycle covers a default subcommand that depends on its own
// parent: the parent's second default dispatch in the same chain must fail instead of looping.
func TestRepeatedDefaultDispatchReportsCycle(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := defaultChildPromptCommands()
	parent := registerMetadataTestCommands(t, commands, "pr-default")
	child := findSubcommand(parent, "app")
	require.NotNil(t, child)
	resetCustomFlags(parent)
	resetCustomFlags(child)
	t.Setenv("PRD_TIER", "web")

	var ran bool
	origRun := child.Run
	child.Run = func(*cobra.Command, []string) { ran = true }
	t.Cleanup(func() { child.Run = origRun })

	parent.SetContext(adapters.WithDefaultDispatch(dependencyContext(t).Context(), child))
	require.True(t, runDefaultSubcommand(parent, &commands[0]))
	assert.False(t, ran, "the repeated default dispatch must not run the subcommand again")
	assert.ErrorIs(t, adapters.DependencyError(parent), errUtils.ErrInvalidConfig)

	// The first default dispatch in a chain still runs.
	parent.SetContext(dependencyContext(t).Context())
	require.True(t, runDefaultSubcommand(parent, &commands[0]))
	assert.True(t, ran)
	assert.NoError(t, adapters.DependencyError(parent))
}

// TestDefaultDispatchAfterDependencyRunReadsFlagEnv covers a command that first runs as a
// dependency with a flag override and then runs again through its parent's default dispatch.
// The second run must read the flag's `env` variable, not the value the dependency set.
func TestDefaultDispatchAfterDependencyRunReadsFlagEnv(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	commands := defaultChildPromptCommands()
	parent := registerMetadataTestCommands(t, commands, "pr-default")
	child := findSubcommand(parent, "app")
	require.NotNil(t, child)
	resetCustomFlags(parent)
	resetCustomFlags(child)
	t.Setenv("PRD_TIER", "web")

	var tiers []string
	origRun := child.Run
	child.Run = func(c *cobra.Command, _ []string) {
		tiers = append(tiers, c.Flag("tier").Value.String())
	}
	t.Cleanup(func() { child.Run = origRun })

	runner := adapters.CustomCommandRunner(parent, func(*cobra.Command) bool { return true })
	require.NoError(t, runner(t.Context(), taskgraph.Ref{
		Kind: taskgraph.KindCommand, Name: "app", Flags: map[string]string{"tier": "api"},
	}))

	parent.SetContext(dependencyContext(t).Context())
	require.True(t, runDefaultSubcommand(parent, &commands[0]))
	assert.Equal(t, []string{"api", "web"}, tiers, "the default dispatch reads PRD_TIER instead of the dependency's override")
}

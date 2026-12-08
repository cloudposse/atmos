package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/customcommand"
	pkgFlags "github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
)

// promptRecorder stubs the interactive seams and records every prompt shown.
type promptRecorder struct {
	prompts []pkgFlags.ChoicePrompt
	answer  func(pkgFlags.ChoicePrompt) (string, error)
}

func stubCustomPrompts(t *testing.T, interactive bool, stacks []string) *promptRecorder {
	t.Helper()
	// Clear the fixtures' env bindings so an inherited value cannot skip a prompt a test expects.
	// A test that needs a value sets it after this call.
	t.Setenv("PR_ENV", "")
	t.Setenv("DEPLOY_REGION", "")
	rec := &promptRecorder{answer: func(p pkgFlags.ChoicePrompt) (string, error) { return p.Options[len(p.Options)-1], nil }}
	origInteractive, origChoose, origConfig := inputPromptsInteractive, chooseInput, customCommandPromptConfig
	inputPromptsInteractive = func() bool { return interactive }
	chooseInput = func(p pkgFlags.ChoicePrompt) (string, error) {
		rec.prompts = append(rec.prompts, p)
		return rec.answer(p)
	}
	customCommandPromptConfig = func() *PromptConfig {
		return &PromptConfig{ListStacks: func(*cobra.Command) ([]string, error) { return stacks, nil }}
	}
	t.Cleanup(func() {
		inputPromptsInteractive, chooseInput, customCommandPromptConfig = origInteractive, origChoose, origConfig
	})
	return rec
}

// runUpToRun walks Cobra's own order for a custom command up to Run: the argument check, flag
// parsing, PreRun, then the required-flag check. It returns the arguments PreRun resolved.
func runUpToRun(t *testing.T, cmd *cobra.Command, args []string) ([]string, error) {
	t.Helper()
	resetCustomFlags(cmd)
	delete(cmd.Annotations, annotationResolvedArgs)
	require.NoError(t, cmd.ParseFlags(args))
	positional := cmd.Flags().Args()
	if err := cmd.Args(cmd, positional); err != nil {
		return nil, err
	}
	cmd.PreRun(cmd, positional)
	if err := cmd.ValidateRequiredFlags(); err != nil {
		return nil, err
	}
	resolved, _, err := customcommand.DecodeArguments(cmd.Annotations[annotationResolvedArgs])
	return resolved, err
}

func promptTestCommands() []schema.Command {
	return []schema.Command{{
		Name:  "pr-deploy",
		Steps: schema.Tasks{{Type: "shell", Command: "true"}},
		Arguments: []schema.CommandArgument{
			{Name: "tier", Description: "Tier to deploy", Required: true, Values: []string{"web", "api"}},
			{Name: "region", Default: "east"},
			{Name: "size", Required: true, Values: []string{"small", "large"}},
		},
		Flags: []schema.CommandFlag{
			{Name: "environment", Shorthand: "e", Description: "Environment to deploy to", Required: true, Values: []string{"dev", "prod"}, Env: "PR_ENV"},
			{Name: "stack", Required: true, Provides: "stack"},
		},
	}}
}

func TestCustomCommandPromptsForMissingRequiredInputs(t *testing.T) {
	rec := stubCustomPrompts(t, true, []string{"plat-dev", "plat-prod"})
	cmd := registerMetadataTestCommands(t, promptTestCommands(), "pr-deploy")

	resolved, err := runUpToRun(t, cmd, nil)
	require.NoError(t, err, "prompted values satisfy the argument count and required flags")

	assert.Equal(t, []string{"api", "east", "large"}, resolved, "optional arguments between prompted ones keep their defaults")
	assert.Equal(t, "prod", cmd.Flag("environment").Value.String())
	assert.Equal(t, "plat-prod", cmd.Flag("stack").Value.String())

	require.Len(t, rec.prompts, 4, "arguments first, then flags")
	assert.Equal(t, pkgFlags.ChoicePrompt{
		Name: "tier", Title: "Tier to deploy", Options: []string{"web", "api"},
		Hint: "Pass it as the first argument to skip this prompt · esc to cancel",
	}, rec.prompts[0])
	assert.Equal(t, "Choose size", rec.prompts[1].Title, "no description falls back to the name")
	assert.Equal(t, "Pass it as the third argument to skip this prompt · esc to cancel", rec.prompts[1].Hint)
	assert.Equal(t, pkgFlags.ChoicePrompt{
		Name: "environment", Title: "Environment to deploy to", Options: []string{"dev", "prod"},
		Hint: "Pass --environment (-e) or set PR_ENV to skip this prompt · esc to cancel",
	}, rec.prompts[2])
	assert.Equal(t, []string{"plat-dev", "plat-prod"}, rec.prompts[3].Options, "a stack flag offers the project's stacks")
	assert.Equal(t, "Pass --stack to skip this prompt · esc to cancel", rec.prompts[3].Hint)
}

func TestCustomCommandPromptSkipsSuppliedInputs(t *testing.T) {
	rec := stubCustomPrompts(t, true, []string{"plat-dev"})
	cmd := registerMetadataTestCommands(t, promptTestCommands(), "pr-deploy")
	t.Setenv("PR_ENV", "dev")

	resolved, err := runUpToRun(t, cmd, []string{"web", "west", "small", "--stack", "plat-dev"})
	require.NoError(t, err)

	assert.Equal(t, []string{"web", "west", "small"}, resolved)
	assert.Equal(t, "dev", cmd.Flag("environment").Value.String(), "env wins over the prompt")
	assert.Empty(t, rec.prompts, "nothing is missing, so nothing is asked")
}

func TestCustomCommandNoPromptOutsideInteractiveTerminal(t *testing.T) {
	rec := stubCustomPrompts(t, false, []string{"plat-dev"})
	cmd := registerMetadataTestCommands(t, promptTestCommands(), "pr-deploy")

	_, err := runUpToRun(t, cmd, nil)
	require.Error(t, err, "missing arguments are still rejected by the count check")
	assert.Empty(t, rec.prompts)

	_, err = runUpToRun(t, cmd, []string{"web", "west", "small"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "required flag(s)")
	assert.Empty(t, rec.prompts)
}

func TestCustomCommandNoPromptWhenAnyMissingInputCannotBeChosen(t *testing.T) {
	rec := stubCustomPrompts(t, true, []string{"plat-dev"})
	commands := promptTestCommands()
	commands[0].Flags = append(commands[0].Flags, schema.CommandFlag{Name: "ticket", Required: true})
	cmd := registerMetadataTestCommands(t, commands, "pr-deploy")

	_, err := runUpToRun(t, cmd, []string{"web", "west", "small"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ticket")
	assert.Empty(t, rec.prompts, "fail on the unpromptable flag before asking for the others")
}

func TestCustomCommandPromptCancelledReturnsError(t *testing.T) {
	rec := stubCustomPrompts(t, true, []string{"plat-dev"})
	rec.answer = func(pkgFlags.ChoicePrompt) (string, error) { return "", errUtils.ErrUserAborted }
	commands := promptTestCommands()
	cmd := registerMetadataTestCommands(t, commands, "pr-deploy")
	resetCustomFlags(cmd)

	args, err := promptForMissingCustomInputs(cmd, &commands[0], nil)
	require.ErrorIs(t, err, errUtils.ErrUserAborted)
	assert.Equal(t, errUtils.ExitCodeSIGINT, errUtils.GetExitCode(err), "a cancel exits like Ctrl-C")
	assert.Empty(t, args, "a cancelled prompt fills in nothing")
	require.Len(t, rec.prompts, 1, "nothing is asked after a cancel")
}

func TestCustomCommandNoPromptWithoutOptions(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	commands := promptTestCommands()
	cmd := registerMetadataTestCommands(t, commands, "pr-deploy")
	resetCustomFlags(cmd)
	require.NoError(t, cmd.PersistentFlags().Set("environment", "dev"))

	args, err := promptForMissingCustomInputs(cmd, &commands[0], []string{"web", "west", "small"})
	require.NoError(t, err)
	assert.Equal(t, []string{"web", "west", "small"}, args)
	assert.False(t, cmd.Flag("stack").Changed, "with no stacks to list, the flag stays missing for Cobra to report")
	assert.Empty(t, rec.prompts)
}

func TestCustomCommandNoPromptForDependencyRuns(t *testing.T) {
	stubCustomPrompts(t, true, []string{"plat-dev"})
	cmd := &cobra.Command{Use: "dep"}
	cmd.SetContext(adapters.WithDependenciesResolved(t.Context()))
	assert.False(t, customCommandCanPrompt(cmd), "dependencies can run concurrently, so they never prompt")

	cmd.SetContext(t.Context())
	assert.True(t, customCommandCanPrompt(cmd))
}

func TestCustomInputPromptable(t *testing.T) {
	withComponent := &schema.Command{Component: &schema.CommandComponent{Type: "terraform"}}
	without := &schema.Command{}

	assert.True(t, customInputPromptable(without, []string{"a"}, ""))
	assert.True(t, customInputPromptable(without, nil, semanticTypeStack))
	assert.True(t, customInputPromptable(withComponent, nil, semanticTypeComponent))
	assert.False(t, customInputPromptable(without, nil, semanticTypeComponent), "a component needs the command's component type")
	assert.False(t, customInputPromptable(withComponent, nil, ""), "nothing to choose from")
}

func TestCustomCommandNoPromptWhenAnyInputHasNoOptions(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	commands := promptTestCommands()
	cmd := registerMetadataTestCommands(t, commands, "pr-deploy")
	resetCustomFlags(cmd)
	t.Setenv("PR_ENV", "")

	args, err := promptForMissingCustomInputs(cmd, &commands[0], nil)
	require.NoError(t, err)
	assert.Empty(t, args)
	assert.Empty(t, rec.prompts, "with no stacks to list, nothing is asked, not even the arguments that have values")
}

func TestCustomCommandPromptsForInheritedRequiredFlag(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	t.Setenv("PR_PARENT_REGION", "")
	commands := []schema.Command{{
		Name: "pr-parent",
		Flags: []schema.CommandFlag{{
			Name: "region", Shorthand: "r", Description: "Region to deploy to", Required: true,
			Values: []string{"east", "west"}, Env: "PR_PARENT_REGION",
		}},
		Commands: []schema.Command{{Name: "pr-child", Steps: schema.Tasks{{Type: "shell", Command: "true"}}}},
	}}
	parent := registerMetadataTestCommands(t, commands, "pr-parent")
	child := findSubcommand(parent, "pr-child")
	require.NotNil(t, child)
	resetCustomFlags(parent)

	_, err := runUpToRun(t, child, nil)
	require.NoError(t, err, "the chosen value satisfies the parent's required flag on the child path")
	assert.Equal(t, "west", child.Flag("region").Value.String())
	require.Len(t, rec.prompts, 1)
	assert.Equal(t, pkgFlags.ChoicePrompt{
		Name: "region", Title: "Region to deploy to", Options: []string{"east", "west"},
		Hint: "Pass --region (-r) or set PR_PARENT_REGION to skip this prompt · esc to cancel",
	}, rec.prompts[0])

	// Set on the command line, the inherited flag is not asked for.
	rec.prompts = nil
	resetCustomFlags(parent)
	_, err = runUpToRun(t, child, []string{"--region", "east"})
	require.NoError(t, err)
	assert.Empty(t, rec.prompts)
}

func defaultChildPromptCommands() []schema.Command {
	return []schema.Command{{
		Name:    "pr-default",
		Default: "app",
		Arguments: []schema.CommandArgument{
			{Name: "target", Required: true, Values: []string{"a", "b"}},
		},
		Flags: []schema.CommandFlag{
			{Name: "region", Required: true, Values: []string{"east", "west"}},
		},
		Commands: []schema.Command{{
			Name:  "app",
			Flags: []schema.CommandFlag{{Name: "tier", Required: true, Values: []string{"web", "api"}, Env: "PRD_TIER"}},
			Steps: schema.Tasks{{Type: "shell", Command: "true"}},
		}},
	}}
}

func TestCustomCommandPromptsForParentFlagsBeforeDefaultDispatch(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	parent := registerMetadataTestCommands(t, defaultChildPromptCommands(), "pr-default")
	resetCustomFlags(parent)

	require.NoError(t, parent.ParseFlags(nil))
	parent.PreRun(parent, nil)
	require.NoError(t, parent.ValidateRequiredFlags(), "the chosen region satisfies Cobra's check before the default dispatch")

	assert.Equal(t, "west", parent.Flag("region").Value.String())
	require.Len(t, rec.prompts, 1, "only the flag is asked; the parent's arguments are unused on the default path")
	assert.Equal(t, "region", rec.prompts[0].Name)
}

func TestDefaultSubcommandKeepsDependencyContext(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	parent := registerMetadataTestCommands(t, defaultChildPromptCommands(), "pr-default")
	child := findSubcommand(parent, "app")
	require.NotNil(t, child)
	commands := defaultChildPromptCommands()
	ran := false
	origRun := child.Run
	child.Run = func(*cobra.Command, []string) { ran = true }
	t.Cleanup(func() { child.Run = origRun })

	dispatch := func(t *testing.T) error {
		t.Helper()
		resetCustomFlags(parent)
		resetCustomFlags(child)
		ran = false
		depCtx, _ := adapters.WithDependencyErrorSink(adapters.WithDependenciesResolved(t.Context()))
		parent.SetContext(depCtx)
		childCtx := child.Context()
		require.True(t, runDefaultSubcommand(parent, &commands[0]))
		assert.Equal(t, childCtx, child.Context(), "the child's own context is restored after the dispatch")
		return adapters.DependencyError(parent)
	}

	t.Setenv("PRD_TIER", "")
	require.NoError(t, dispatch(t))
	assert.True(t, ran)
	assert.Empty(t, rec.prompts, "a default child of a dependency never prompts")

	t.Setenv("PRD_TIER", "db")
	err := dispatch(t)
	require.ErrorIs(t, err, errUtils.ErrInvalidFlagValue, "the child's PreRun failure reaches the dependency's sink")
	assert.False(t, ran, "the child's Run is skipped after its PreRun failed")
}

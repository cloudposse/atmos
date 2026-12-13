package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/script"
)

// choiceSpec declares a standalone program with a required argument and flag that have choices.
func choiceSpec() *script.CommandSpec {
	return &script.CommandSpec{
		Name: "deploy",
		Args: []*flags.PositionalArgSpec{
			{Name: "tier", Description: "Tier to deploy", Required: true, ValidValues: []string{"web", "api"}},
		},
		Flags: []flags.Flag{
			&flags.StringFlag{
				Name: "region", Shorthand: "r", Description: "Region to deploy to", Required: true,
				ValidValues: []string{"east", "west"}, EnvVars: []string{"DEPLOY_REGION"},
			},
		},
	}
}

func parseChoiceSpec(t *testing.T, spec *script.CommandSpec, args ...string) (script.CommandInput, error) {
	t.Helper()
	var stdout bytes.Buffer
	return standaloneCommandParser(&script.File{Path: "deploy.star", Args: args}, &stdout)(t.Context(), *spec)
}

func TestStandaloneCommandPromptsForMissingChoices(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	input, err := parseChoiceSpec(t, choiceSpec())
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"tier": "api"}, input.Args)
	assert.Equal(t, "west", input.Flags["region"])
	require.Len(t, rec.prompts, 2, "the argument first, then the flag")
	assert.Equal(t, flags.ChoicePrompt{
		Name: "tier", Title: "Tier to deploy", Options: []string{"web", "api"},
		Hint: "Pass it as the first argument to skip this prompt · esc to cancel",
	}, rec.prompts[0])
	assert.Equal(t, flags.ChoicePrompt{
		Name: "region", Title: "Region to deploy to", Options: []string{"east", "west"},
		Hint: "Pass --region (-r) or set DEPLOY_REGION to skip this prompt · esc to cancel",
	}, rec.prompts[1])
}

func TestStandaloneCommandPromptSkipsSuppliedInputs(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	t.Setenv("DEPLOY_REGION", "east")
	input, err := parseChoiceSpec(t, choiceSpec(), "web")
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"tier": "web"}, input.Args)
	assert.Equal(t, "east", input.Flags["region"], "the env binding wins over the prompt")
	assert.Empty(t, rec.prompts)
}

func TestStandaloneCommandNoPromptOutsideInteractiveTerminal(t *testing.T) {
	rec := stubCustomPrompts(t, false, nil)
	_, err := parseChoiceSpec(t, choiceSpec())
	require.ErrorIs(t, err, errUtils.ErrScriptUsage)
	assert.Contains(t, err.Error(), "missing required argument")
	assert.Empty(t, rec.prompts)
}

func TestStandaloneCommandNoPromptWhenAnyMissingInputHasNoChoices(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	spec := choiceSpec()
	spec.Flags = append(spec.Flags, &flags.StringFlag{Name: "ticket", Required: true})
	_, err := parseChoiceSpec(t, spec)
	require.ErrorIs(t, err, errUtils.ErrScriptUsage)
	assert.Empty(t, rec.prompts, "fail on the input without choices before asking for the others")
}

func TestStandaloneCommandPromptCancelled(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	rec.answer = func(flags.ChoicePrompt) (string, error) { return "", errUtils.ErrUserAborted }
	_, err := parseChoiceSpec(t, choiceSpec())
	require.ErrorIs(t, err, errUtils.ErrUserAborted)
	assert.Equal(t, errUtils.ExitCodeSIGINT, errUtils.GetExitCode(err), "a cancel exits like Ctrl-C")
	var refusal *script.HostRefusal
	assert.ErrorAs(t, err, &refusal, "a cancel is reported without a Starlark traceback")
	assert.Len(t, rec.prompts, 1, "nothing is asked after a cancel")
}

func TestStandaloneCommandArgumentChoices(t *testing.T) {
	stubCustomPrompts(t, false, nil)
	t.Setenv("DEPLOY_REGION", "east")

	_, err := parseChoiceSpec(t, choiceSpec(), "db")
	require.ErrorIs(t, err, errUtils.ErrScriptUsage, "a value outside the choices is a usage error")
	assert.Contains(t, err.Error(), `invalid value "db" for argument <tier> (valid values: web, api)`)

	_, err = parseChoiceSpec(t, choiceSpec(), "")
	require.ErrorIs(t, err, errUtils.ErrScriptUsage, "an explicit empty value is checked against the choices too")
	assert.Contains(t, err.Error(), `invalid value "" for argument <tier>`)

	spec := choiceSpec()
	spec.Args[0].ValidValues = append(spec.Args[0].ValidValues, "")
	input, err := parseChoiceSpec(t, spec, "")
	require.NoError(t, err, "an empty value is accepted when the choices include it")
	assert.Equal(t, "", input.Args["tier"])

	var stdout bytes.Buffer
	_, err = standaloneCommandParser(&script.File{Path: "deploy.star", Args: []string{"--help"}}, &stdout)(t.Context(), *choiceSpec())
	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "<tier>  Tier to deploy (one of: web, api)")
}

func TestStandaloneCommandDisabledExperimentalRefusesBeforePrompting(t *testing.T) {
	rec := stubCustomPrompts(t, true, nil)
	spec := choiceSpec()
	spec.Experimental = true
	var stdout bytes.Buffer
	_, err := standaloneCommandParser(&script.File{Path: "deploy.star"}, &stdout, withExperimentalMode(experimentalModeDisable))(t.Context(), *spec)
	require.ErrorIs(t, err, errUtils.ErrExperimentalDisabled)
	assert.Empty(t, rec.prompts, "a disabled program never asks for input it will not use")
}

func TestStandaloneCommandPromptKeepsListChoiceWhole(t *testing.T) {
	stubCustomPrompts(t, true, nil)
	spec := &script.CommandSpec{
		Name: "zones",
		Flags: []flags.Flag{&flags.StringSliceFlag{
			Name: "zone", Required: true, ValidValues: []string{"us,east", `say "hi"`},
		}},
	}
	for _, choice := range spec.Flags[0].(*flags.StringSliceFlag).ValidValues {
		rec := stubCustomPrompts(t, true, nil)
		rec.answer = func(flags.ChoicePrompt) (string, error) { return choice, nil }
		input, err := parseChoiceSpec(t, spec)
		require.NoError(t, err, choice)
		assert.Equal(t, []string{choice}, input.Flags["zone"], "a chosen list value stays one element")
	}
}

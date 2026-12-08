package cmd

import (
	"context"
	"errors"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	errUtils "github.com/cloudposse/atmos/errors"
	pkgFlags "github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph/adapters"
)

// Seams for the interactive input prompts of custom commands and standalone programs, replaced in
// tests.
var (
	inputPromptsInteractive   = pkgFlags.IsInteractive
	chooseInput               = pkgFlags.PromptForChoice
	customCommandPromptConfig = DefaultPromptConfig
)

// customCommandCanPrompt reports whether a run of the command may ask for missing inputs: the
// terminal is interactive and the command is not running as another command's dependency, where
// dependencies can run concurrently.
func customCommandCanPrompt(cmd *cobra.Command) bool {
	return !adapters.DependenciesAlreadyResolved(cmd) && inputPromptsInteractive()
}

// customInputPromptable reports whether a missing input can be chosen from a list: it has
// `values:`, or it provides a stack, or it provides a component of the command's component type.
func customInputPromptable(commandConfig *schema.Command, values []string, provides string) bool {
	if len(values) > 0 {
		return true
	}
	switch provides {
	case semanticTypeStack:
		return true
	case semanticTypeComponent:
		return commandConfig.Component != nil
	}
	return false
}

// missingCustomArguments returns the positions of required arguments without a default that the
// first supplied positional values leave unset.
func missingCustomArguments(commandConfig *schema.Command, supplied int) []int {
	var missing []int
	for i := supplied; i < len(commandConfig.Arguments); i++ {
		arg := &commandConfig.Arguments[i]
		if arg.Required && arg.Default == "" {
			missing = append(missing, i)
		}
	}
	return missing
}

// missingFlag is a required custom command flag, the command's own or inherited from a parent
// custom command, that the run has not set.
type missingFlag struct {
	flag        *pflag.Flag
	values      []string
	provides    string
	description string
	env         string
}

// missingCustomFlags returns the required flags the run sees, its own and those inherited from
// parent custom commands, that neither the command line nor an `env` variable set. Cobra checks
// inherited required flags too, so they are prompted for like the command's own.
func missingCustomFlags(cmd *cobra.Command) []missingFlag {
	var missing []missingFlag
	for _, flag := range customFlagsOf(cmd) {
		if flag.Changed || flagAnnotation(flag, cobra.BashCompOneRequiredFlag) != annotationValueTrue {
			continue
		}
		missing = append(missing, missingFlag{
			flag:        flag,
			values:      flag.Annotations[flagAnnotationValues],
			provides:    flagAnnotation(flag, flagAnnotationProvides),
			description: flagAnnotation(flag, flagAnnotationDescription),
			env:         flagAnnotation(flag, flagAnnotationEnv),
		})
	}
	return missing
}

// customArgumentsCanBePrompted reports whether every missing required argument can be chosen
// interactively in this run, so the argument count check can leave them to the prompt.
func customArgumentsCanBePrompted(cmd *cobra.Command, commandConfig *schema.Command, supplied int) bool {
	missing := missingCustomArguments(commandConfig, supplied)
	if len(missing) == 0 || !customCommandCanPrompt(cmd) {
		return false
	}
	for _, i := range missing {
		arg := &commandConfig.Arguments[i]
		if !customInputPromptable(commandConfig, arg.Values, arg.EffectiveProvides()) {
			return false
		}
	}
	return true
}

// promptForMissingCustomInputs asks for the required arguments and flags that are still unset
// after the command line and `env`, before Cobra rejects them as missing. It prompts only when
// every missing input can be chosen from a list, so an input that cannot be prompted for fails
// right away instead of after the user has answered the others. It returns the positional
// arguments with the chosen values filled in; without a prompt it returns them unchanged and the
// usual missing-input errors follow.
func promptForMissingCustomInputs(cmd *cobra.Command, commandConfig *schema.Command, args []string) ([]string, error) {
	if !customCommandCanPrompt(cmd) {
		return args, nil
	}
	return promptForInputs(cmd, commandConfig, args, missingCustomArguments(commandConfig, len(args)))
}

// promptForMissingCustomFlags asks only for the missing required flags, its own and inherited.
// A command that dispatches to its default subcommand uses it: Cobra checks the command's
// required flags before the dispatch, and its positional arguments are not used on that path.
func promptForMissingCustomFlags(cmd *cobra.Command, commandConfig *schema.Command) error {
	if !customCommandCanPrompt(cmd) {
		return nil
	}
	_, err := promptForInputs(cmd, commandConfig, nil, nil)
	return err
}

// promptForInputs prompts for the given missing arguments and every missing required flag.
func promptForInputs(cmd *cobra.Command, commandConfig *schema.Command, args []string, missingArgs []int) ([]string, error) {
	missingFlags := missingCustomFlags(cmd)
	if len(missingArgs) == 0 && len(missingFlags) == 0 || !allCustomInputsPromptable(commandConfig, missingArgs, missingFlags) {
		return args, nil
	}

	prompter := &customInputPrompter{cmd: cmd, commandConfig: commandConfig, config: customCommandPromptConfig()}
	// Resolve every option list before the first prompt, so an input with nothing to choose from
	// (such as a stack prompt in a project without stacks) fails right away instead of after the
	// user has answered the others.
	plan, ok := prompter.plan(missingArgs, missingFlags)
	if !ok {
		return args, nil
	}
	return prompter.ask(args, plan)
}

// allCustomInputsPromptable reports whether every missing argument and flag can be chosen from a list.
func allCustomInputsPromptable(commandConfig *schema.Command, missingArgs []int, missingFlags []missingFlag) bool {
	for _, i := range missingArgs {
		arg := &commandConfig.Arguments[i]
		if !customInputPromptable(commandConfig, arg.Values, arg.EffectiveProvides()) {
			return false
		}
	}
	for _, flag := range missingFlags {
		if !customInputPromptable(commandConfig, flag.values, flag.provides) {
			return false
		}
	}
	return true
}

// customInputPrompter asks for the missing inputs of one custom command run.
type customInputPrompter struct {
	cmd           *cobra.Command
	commandConfig *schema.Command
	config        *PromptConfig
	stacksMap     map[string]any
}

// pendingChoice is one prompt to show: for the argument at argIndex, or for flag.
type pendingChoice struct {
	prompt   pkgFlags.ChoicePrompt
	argIndex int
	flag     *pflag.Flag
}

// plan builds the prompts for the missing arguments, in order, then the missing flags, with
// their options resolved. It reports false when any of them has nothing to choose from.
func (p *customInputPrompter) plan(missingArgs []int, missingFlags []missingFlag) ([]pendingChoice, bool) {
	// Sized from one length: a capacity computed as the sum of two lengths is flagged by CodeQL as
	// an allocation size that may overflow. The flags append past it.
	plan := make([]pendingChoice, 0, len(missingArgs))
	for _, i := range missingArgs {
		arg := &p.commandConfig.Arguments[i]
		options := p.options(arg.Values, arg.EffectiveProvides())
		if len(options) == 0 {
			return nil, false
		}
		plan = append(plan, pendingChoice{argIndex: i, prompt: pkgFlags.ChoicePrompt{
			Name: arg.Name, Title: pkgFlags.ChoiceTitle(arg.Description, arg.Name),
			Hint: pkgFlags.ArgumentSkipHint(i), Options: options,
		}})
	}
	for _, missing := range missingFlags {
		options := p.options(missing.values, missing.provides)
		if len(options) == 0 {
			return nil, false
		}
		name := missing.flag.Name
		plan = append(plan, pendingChoice{argIndex: -1, flag: missing.flag, prompt: pkgFlags.ChoicePrompt{
			Name: name, Title: pkgFlags.ChoiceTitle(missing.description, name),
			Hint: pkgFlags.FlagSkipHint(name, missing.flag.Shorthand, missing.env), Options: options,
		}})
	}
	return plan, true
}

// ask shows each planned prompt. A chosen flag is set on the flag itself, which satisfies
// `required` for an inherited flag as for one of the command's own. Chosen
// arguments fill args up to the last missing one, and the optional arguments in between get
// their defaults. A cancelled prompt stops without filling anything in.
func (p *customInputPrompter) ask(args []string, plan []pendingChoice) ([]string, error) {
	chosen := map[int]string{}
	last := -1
	for _, choice := range plan {
		value, err := chooseInput(choice.prompt)
		if err != nil {
			return args, promptCancelled(err)
		}
		if choice.flag != nil {
			if err := choice.flag.Value.Set(value); err != nil {
				return args, err
			}
			choice.flag.Changed = true
			continue
		}
		chosen[choice.argIndex] = value
		last = max(last, choice.argIndex)
	}
	filled := append([]string(nil), args...)
	for i := len(args); i <= last; i++ {
		if value, ok := chosen[i]; ok {
			filled = append(filled, value)
			continue
		}
		filled = append(filled, p.commandConfig.Arguments[i].Default)
	}
	return filled, nil
}

// promptCancelled gives a cancelled prompt the exit status of Ctrl-C, as other Atmos selectors do.
func promptCancelled(err error) error {
	if errors.Is(err, errUtils.ErrUserAborted) {
		return errUtils.WithExitCode(err, errUtils.ExitCodeSIGINT)
	}
	return err
}

// options lists the values to choose from: the declared `values:`, or the project's stacks or
// components for an input that provides one. Listing failures leave nothing to choose from.
func (p *customInputPrompter) options(values []string, provides string) []string {
	if len(values) > 0 {
		return values
	}
	switch provides {
	case semanticTypeStack:
		stacks, err := p.config.ListStacks(p.cmd)
		if err != nil {
			return nil
		}
		return stacks
	case semanticTypeComponent:
		if p.commandConfig.Component == nil {
			return nil
		}
		if p.stacksMap == nil {
			stacksMap, err := p.config.LoadStacksMap()
			if err != nil {
				return nil
			}
			p.stacksMap = stacksMap
		}
		components, err := p.config.ListComponents(context.Background(), p.commandConfig.Component.Type, p.stacksMap)
		if err != nil {
			return nil
		}
		return components
	}
	return nil
}

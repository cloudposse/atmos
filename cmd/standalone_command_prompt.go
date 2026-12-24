package cmd

import (
	"bytes"
	"encoding/csv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/script"
)

// promptForMissingStandaloneInputs asks for a standalone program's required arguments and flags
// that the command line and the flags' env bindings left unset, when the terminal is interactive
// and every missing input declares choices. An input without choices fails right away with the
// usual usage error instead of after the user has answered the others. Chosen flags are set on
// the command; chosen arguments are returned to append to the positional values. A cancelled
// prompt is the host's refusal, so the program stops without a traceback.
func promptForMissingStandaloneInputs(cmd *cobra.Command, spec *script.CommandSpec) ([]string, error) {
	defer perf.Track(nil, "cmd.promptForMissingStandaloneInputs")()

	if !inputPromptsInteractive() {
		return nil, nil
	}
	supplied := len(cmd.Flags().Args())
	missingArgs := missingStandaloneArguments(spec, supplied)
	missingFlags := missingStandaloneFlags(cmd, spec)
	if len(missingArgs) == 0 && len(missingFlags) == 0 || !allStandaloneInputsHaveChoices(missingArgs, missingFlags) {
		return nil, nil
	}
	prompted, err := promptStandaloneArguments(missingArgs, supplied)
	if err != nil {
		return nil, err
	}
	if err := promptStandaloneFlags(cmd, missingFlags); err != nil {
		return nil, err
	}
	return prompted, nil
}

// allStandaloneInputsHaveChoices reports whether every missing argument and flag declares choices.
func allStandaloneInputsHaveChoices(missingArgs []*flags.PositionalArgSpec, missingFlags []flags.Flag) bool {
	for _, arg := range missingArgs {
		if len(arg.ValidValues) == 0 {
			return false
		}
	}
	for _, flag := range missingFlags {
		if len(standaloneFlagChoices(flag)) == 0 {
			return false
		}
	}
	return true
}

// promptStandaloneArguments asks for each missing argument in order, starting at the position
// after the supplied ones, and returns the chosen values.
func promptStandaloneArguments(missing []*flags.PositionalArgSpec, position int) ([]string, error) {
	var prompted []string
	for _, arg := range missing {
		value, err := chooseInput(flags.ChoicePrompt{
			Name: arg.Name, Title: flags.ChoiceTitle(arg.Description, arg.Name),
			Hint: flags.ArgumentSkipHint(position), Options: arg.ValidValues,
		})
		if err != nil {
			return nil, &script.HostRefusal{Err: promptCancelled(err)}
		}
		prompted = append(prompted, value)
		position++
	}
	return prompted, nil
}

// promptStandaloneFlags asks for each missing flag and sets it on the command.
func promptStandaloneFlags(cmd *cobra.Command, missing []flags.Flag) error {
	for _, flag := range missing {
		env := ""
		if names := flag.GetEnvVars(); len(names) > 0 {
			env = names[0]
		}
		value, err := chooseInput(flags.ChoicePrompt{
			Name: flag.GetName(), Title: flags.ChoiceTitle(flag.GetDescription(), flag.GetName()),
			Hint: flags.FlagSkipHint(flag.GetName(), flag.GetShorthand(), env), Options: standaloneFlagChoices(flag),
		})
		if err != nil {
			return &script.HostRefusal{Err: promptCancelled(err)}
		}
		if err := cmd.Flags().Set(flag.GetName(), promptedFlagValue(flag, value)); err != nil {
			return err
		}
	}
	return nil
}

// missingStandaloneArguments returns the required arguments after the first supplied ones.
// Required arguments precede optional ones, so they form one run from the first missing position.
func missingStandaloneArguments(spec *script.CommandSpec, supplied int) []*flags.PositionalArgSpec {
	var missing []*flags.PositionalArgSpec
	for index := supplied; index < len(spec.Args); index++ {
		if spec.Args[index].Required {
			missing = append(missing, spec.Args[index])
		}
	}
	return missing
}

// missingStandaloneFlags returns the required flags set neither on the command line nor through
// their env binding.
func missingStandaloneFlags(cmd *cobra.Command, spec *script.CommandSpec) []flags.Flag {
	var missing []flags.Flag
	for _, flag := range spec.Flags {
		if !flag.IsRequired() || cmd.Flags().Changed(flag.GetName()) {
			continue
		}
		if _, _, hasEnv := standaloneFlagEnvironment(flag); hasEnv {
			continue
		}
		missing = append(missing, flag)
	}
	return missing
}

// standaloneFlagChoices returns a flag's declared choices, or nil when it has none.
func standaloneFlagChoices(flag flags.Flag) []string {
	if choices, ok := flag.(interface{ GetValidValues() []string }); ok {
		return choices.GetValidValues()
	}
	return nil
}

// promptedFlagValue encodes a chosen value for the flag's parser. A list flag parses its value as
// CSV, so a choice that contains a comma or a quote is written as one quoted CSV field and stays
// one list element. Other flags take the choice as is.
func promptedFlagValue(flag flags.Flag, value string) string {
	if _, ok := flag.(*flags.StringSliceFlag); !ok {
		return value
	}
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	// Writing to a bytes.Buffer cannot fail.
	_ = writer.Write([]string{value})
	writer.Flush()
	return strings.TrimSuffix(buf.String(), "\n")
}

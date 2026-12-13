package flags

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"

	errUtils "github.com/cloudposse/atmos/errors"
	uiutils "github.com/cloudposse/atmos/internal/tui/utils"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui"
)

// defaultChoiceHint is the help line under a selector that has nothing more specific to say.
const defaultChoiceHint = "Press ctrl+c or esc to cancel"

// cancelHint ends a skip hint so the selector still says how to back out.
const cancelHint = " · esc to cancel"

// ChoicePrompt describes one interactive single-choice selection.
type ChoicePrompt struct {
	// Name is the flag or argument being chosen, used in the confirmation line and errors.
	Name string
	// Title is the question shown above the options.
	Title string
	// Hint is the help line under the title, such as how to skip the prompt next time.
	Hint string
	// Options are the values to choose from.
	Options []string
}

// PromptForChoice shows an interactive Huh selector for one value and returns the choice.
// It fails with ErrInteractiveModeNotAvailable outside an interactive terminal, with
// ErrNoOptionsAvailable when there is nothing to choose from, and with ErrUserAborted when the
// user cancels.
func PromptForChoice(prompt ChoicePrompt) (string, error) {
	defer perf.Track(nil, "flags.PromptForChoice")()

	if !isInteractive() {
		return "", errUtils.ErrInteractiveModeNotAvailable
	}
	if len(prompt.Options) == 0 {
		return "", fmt.Errorf("%w: %s", errUtils.ErrNoOptionsAvailable, prompt.Name)
	}
	hint := prompt.Hint
	if hint == "" {
		hint = defaultChoiceHint
	}

	var choice string

	// Create custom keymap that adds ESC to quit keys.
	keyMap := huh.NewDefaultKeyMap()
	keyMap.Quit = key.NewBinding(
		key.WithKeys("ctrl+c", "esc"),
		key.WithHelp("ctrl+c/esc", "quit"),
	)

	// Use Form with Group (like auth identity selector) for better cursor behavior.
	// This approach lets the cursor move through the list instead of scrolling the list.
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(prompt.Title).
				Description(hint).
				Options(huh.NewOptions(prompt.Options...)...).
				Value(&choice),
		),
	).WithKeyMap(keyMap).WithTheme(uiutils.NewAtmosHuhTheme())

	// Run form.
	if err := runForm(form); err != nil {
		// Check if user aborted (Ctrl+C, ESC, etc.).
		if errors.Is(err, huh.ErrUserAborted) {
			ui.Warning("Selection cancelled")
			return "", errUtils.ErrUserAborted
		}
		return "", fmt.Errorf("prompt failed: %w", err)
	}

	// Show what was selected for terminal history visibility.
	ui.Infof("Selected %s `%s`", prompt.Name, choice)

	return choice, nil
}

// ChoiceTitle returns the question for a prompt: the input's description when it has one,
// otherwise "Choose <name>".
func ChoiceTitle(description, name string) string {
	defer perf.Track(nil, "flags.ChoiceTitle")()

	if strings.TrimSpace(description) != "" {
		return strings.TrimSpace(description)
	}
	return "Choose " + name
}

// FlagSkipHint tells the user how to give a flag without the prompt next time: on the command
// line, with its shorthand when it has one, or through its environment variable.
func FlagSkipHint(name, shorthand, env string) string {
	defer perf.Track(nil, "flags.FlagSkipHint")()

	flag := "--" + name
	if shorthand != "" {
		flag += " (-" + shorthand + ")"
	}
	if env != "" {
		return "Pass " + flag + " or set " + env + " to skip this prompt" + cancelHint
	}
	return "Pass " + flag + " to skip this prompt" + cancelHint
}

// ArgumentSkipHint tells the user how to give the positional argument at the zero-based
// position without the prompt next time.
func ArgumentSkipHint(position int) string {
	defer perf.Track(nil, "flags.ArgumentSkipHint")()

	ordinals := []string{"first", "second", "third", "fourth", "fifth"}
	where := fmt.Sprintf("argument %d", position+1)
	if position >= 0 && position < len(ordinals) {
		where = "the " + ordinals[position] + " argument"
	}
	return "Pass it as " + where + " to skip this prompt" + cancelHint
}

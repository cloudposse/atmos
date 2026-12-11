// Package prompt provides the positional value form used by Atmos commands and native plugins.
package prompt

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"

	errUtils "github.com/cloudposse/atmos/errors"
	uiutils "github.com/cloudposse/atmos/internal/tui/utils"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Value selects a known option or reads a required literal when options is nil.
// The caller chooses the terminal and enforces interactive admission before calling.
func Value(title string, options []string, run func(*huh.Form) error) (string, error) {
	defer perf.Track(nil, "prompt.Value")()
	var value string
	var field huh.Field
	if options == nil {
		field = huh.NewInput().Title(title).Description("Press ctrl+c or esc to cancel").Value(&value).Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return errUtils.ErrInvalidArguments
			}
			return nil
		})
	} else {
		if len(options) == 0 {
			return "", fmt.Errorf("%w: %s", errUtils.ErrNoOptionsAvailable, title)
		}
		field = huh.NewSelect[string]().Title(title).Description("Press ctrl+c or esc to cancel").Options(huh.NewOptions(options...)...).Value(&value)
	}
	keys := huh.NewDefaultKeyMap()
	keys.Quit = key.NewBinding(key.WithKeys("ctrl+c", "esc"), key.WithHelp("ctrl+c/esc", "quit"))
	form := huh.NewForm(huh.NewGroup(field)).WithKeyMap(keys).WithTheme(uiutils.NewAtmosHuhTheme())
	if err := run(form); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return "", errUtils.ErrUserAborted
		}
		return "", fmt.Errorf("prompt failed: %w", err)
	}
	return value, nil
}

package exec

import (
	"fmt"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
)

// chooseAtlantisTemplate is the CLI's resolver for ambiguous template names.
// Programmatic callers use ambiguousAtlantisTemplate directly.
func chooseAtlantisTemplate(kind string, names []string) (string, error) {
	if !flags.IsInteractive() {
		return "", ambiguousAtlantisTemplate(kind, names)
	}
	return flags.PromptForValue(kind+" template", "Choose an Atlantis "+kind+" template", slices.Sorted(slices.Values(names)))
}

func ambiguousAtlantisTemplate(kind string, names []string) error {
	return fmt.Errorf("%w: multiple Atlantis %s templates are configured (%s). Select one with --%s-template",
		errUtils.ErrMissingInput, kind, strings.Join(slices.Sorted(slices.Values(names)), ", "), kind)
}

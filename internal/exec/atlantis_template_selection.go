package exec

import (
	"slices"

	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/flags"
)

// chooseAtlantisTemplate is the CLI's resolver for ambiguous template names.
// Programmatic callers use atlantis.AmbiguousTemplate directly.
func chooseAtlantisTemplate(kind string, names []string) (string, error) {
	if !flags.IsInteractive() {
		return "", atlantis.AmbiguousTemplate(kind, names)
	}
	return flags.PromptForValue(kind+" template", "Choose an Atlantis "+kind+" template", slices.Sorted(slices.Values(names)))
}

package exec

import (
	"fmt"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
)

// checkUniqueComponentNames fails when two component types define the same component name in one
// stack (FR-016). The output function finds its source by name, so a name has to mean one component.
// The check runs for every stack, whether or not the stack uses the output function, and for every
// edition: it is a deliberate break (FR-016). The config is
// the merged stack manifest, so the components that imports contribute are included.
func checkUniqueComponentNames(stackName string, config map[string]any) error {
	defer perf.Track(nil, "exec.checkUniqueComponentNames")()

	components, _ := config[cfg.ComponentsSectionName].(map[string]any)

	typesByName := map[string][]string{}
	for componentType, section := range components {
		byName, ok := section.(map[string]any)
		if !ok {
			continue
		}
		for name := range byName {
			typesByName[name] = append(typesByName[name], componentType)
		}
	}

	names := make([]string, 0, len(typesByName))
	for name, types := range typesByName {
		if len(types) > 1 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	// The first name in alphabetical order gives a stable message. The others are listed with it.
	sort.Strings(names)

	var duplicates []string
	for _, name := range names {
		types := typesByName[name]
		sort.Strings(types)
		duplicates = append(duplicates, fmt.Sprintf("%q is defined as %s", name, strings.Join(types, " and ")))
	}

	return errUtils.Build(errUtils.ErrDuplicateComponentName).
		WithExplanationf("In stack %q, %s.", stackName, strings.Join(duplicates, "; ")).
		WithHint("Rename one of the components so that each name is used by one component type only.").
		WithContext("stack", stackName).
		Err()
}

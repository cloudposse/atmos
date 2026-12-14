package exec

import (
	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
)

// The `overrides` of a manifest apply to the components it defines and to everything it imports. The
// overrides that an imported manifest defines (or receives from its own imports) also apply to the
// manifests imported after it by the same importer, as documented for "import order matters".
//
// Earlier editions also returned an import's overrides up the import chain: they were applied to the
// components defined inline in the importing manifest, and passed on to the manifests imported after
// the importer by its own importer. Projects pinned before overridesImportScopeBehavior keep that.

// overridesImportScopeBehavior is the edition behavior key for scoped import overrides.
const overridesImportScopeBehavior = "stacks.overrides_import_scope"

// importOverridesScope holds the import overrides that a manifest received from its importer, which are
// the earlier imports' overrides, and whether the overrides of its own imports stay inside it.
type importOverridesScope struct {
	scoped    bool
	terraform map[string]any
	helmfile  map[string]any
	global    map[string]any
}

// newImportOverridesScope records the import overrides a manifest received and selects the behavior
// for the active edition. A malformed edition pin is returned as an error.
func newImportOverridesScope(atmosConfig *schema.AtmosConfiguration, terraform, helmfile, global map[string]any) (importOverridesScope, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	scoped, err := edition.BehaviorChanged(pin, overridesImportScopeBehavior)
	if err != nil {
		return importOverridesScope{}, err
	}
	return importOverridesScope{scoped: scoped, terraform: terraform, helmfile: helmfile, global: global}, nil
}

// forInlineComponents returns the import overrides that apply to the components defined inline in the
// manifest: the overrides it received (received), or with earlier editions every import override
// accumulated while processing its imports (accumulated).
func (s importOverridesScope) forInlineComponents(received, accumulated map[string]any) map[string]any {
	if s.scoped {
		return received
	}
	return accumulated
}

// forImporter returns the import overrides the manifest hands back to its importer. With scoped import
// overrides, the importer only receives the manifest's own (inline) overrides, which the caller returns
// separately, so the overrides of the manifest's imports stay inside it.
func (s importOverridesScope) forImporter(accumulated map[string]any) map[string]any {
	if s.scoped {
		return map[string]any{}
	}
	return accumulated
}

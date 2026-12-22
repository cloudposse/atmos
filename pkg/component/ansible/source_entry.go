package ansible

import (
	"fmt"
	"path/filepath"
	"slices"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
)

// validateSourcePlaybook prevents a local-only file left by migration from
// standing in for a playbook removed from the selected revision.
func validateSourcePlaybook(checkout, dir, playbook string) error {
	defer perf.Track(nil, "ansible.validateSourcePlaybook")()
	if playbook == "" {
		return nil
	}
	root, err := filepath.Abs(checkout)
	if err != nil {
		return fmt.Errorf("%w: resolve checkout: %w", errUtils.ErrSourceProvision, err)
	}
	path := playbook
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	name, err := filepath.Rel(root, path)
	if err != nil {
		return fmt.Errorf("%w: locate playbook: %w", errUtils.ErrSourceProvision, err)
	}
	inventory, err := source.InventoryFiles(root)
	if err != nil {
		return err
	}
	if !slices.Contains(inventory, filepath.ToSlash(name)) {
		return fmt.Errorf("%w: playbook %s is absent from the selected source inventory; inspect the pinned source before running", errUtils.ErrSourceProvision, playbook)
	}
	return nil
}

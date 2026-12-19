package list

import (
	"errors"

	errUtils "github.com/cloudposse/atmos/errors"
)

// The command renderer owns diagnostics. Keep actionable provider errors intact.
func instanceError(stage, err error) error {
	if errors.Is(err, errUtils.ErrPluginUnsupportedExtension) {
		return err
	}
	return errors.Join(stage, err)
}

package vendor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestVendorVerifyCmd_SelectorMatchingNoLockEntryErrors proves a --component that has no entry in
// vendor.lock.yaml fails instead of passing as "no drift", while a selector that does match a
// locked component keeps succeeding.
func TestVendorVerifyCmd_SelectorMatchingNoLockEntryErrors(t *testing.T) {
	t.Run("unknown component errors", func(t *testing.T) {
		writeVerifyLockFixture(t)
		setupVendorUICapture(t)

		cmd := newVendorVerifyTestCmd()
		require.NoError(t, cmd.Flags().Set("component", "not-vendored"))
		err := vendorVerifyCmd.RunE(cmd, nil)

		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrVendorSelectorNoLockMatch)
		assert.Contains(t, err.Error(), "not-vendored")
	})

	t.Run("locked component succeeds", func(t *testing.T) {
		writeVerifyLockFixture(t)
		stderr := setupVendorUICapture(t)

		cmd := newVendorVerifyTestCmd()
		require.NoError(t, cmd.Flags().Set("component", "mock"))
		err := vendorVerifyCmd.RunE(cmd, nil)

		require.NoError(t, err)
		assert.Contains(t, plainOutput(stderr.String()), "No drift detected")
	})
}

// TestVendorCleanCmd_SelectorMatchingNoLockEntryErrors proves a --component that has no entry in
// vendor.lock.yaml fails instead of reporting success, and leaves every lock-owned file in place.
func TestVendorCleanCmd_SelectorMatchingNoLockEntryErrors(t *testing.T) {
	filePath := writeCleanLockFixture(t)
	setupVendorUICapture(t)

	cmd := newVendorCleanTestCmd()
	require.NoError(t, cmd.Flags().Set("component", "not-vendored"))
	err := vendorCleanCmd.RunE(cmd, nil)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrVendorSelectorNoLockMatch)
	assert.FileExists(t, filePath, "a selector matching nothing must not remove any file")
}

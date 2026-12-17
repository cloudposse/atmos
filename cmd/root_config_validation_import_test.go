package cmd

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestHandleConfigInitError_ConfigValidationRequiredImport verifies the config validation
// commands still run on a config decode error but fail on a required import that cannot load.
func TestHandleConfigInitError_ConfigValidationRequiredImport(t *testing.T) {
	importErr := fmt.Errorf("%w: missing.yaml: failed to resolve local import path", errUtils.ErrRequiredImportFailed)
	decodeErr := errors.New("cannot decode atmos.yaml")

	for _, args := range [][]string{
		{"atmos", "validate", "config"},
		{"atmos", "config", "validate"},
		{"atmos", "validate", "schema", "config"},
	} {
		t.Run(fmt.Sprint(args[1:]), func(t *testing.T) {
			_ = NewTestKit(t)

			err := handleConfigInitErrorWithArgs(importErr, &schema.AtmosConfiguration{}, args)
			require.ErrorIs(t, err, errUtils.ErrRequiredImportFailed, "a required import failure must fail validation")

			assert.NoError(t, handleConfigInitErrorWithArgs(decodeErr, &schema.AtmosConfiguration{}, args),
				"a decode error is reported by the schema validator, so the command must still run")
		})
	}
}

func TestConfigValidationToleratesInitError(t *testing.T) {
	assert.True(t, configValidationToleratesInitError(errors.New("decode failed")))
	assert.False(t, configValidationToleratesInitError(fmt.Errorf("wrapped: %w", errUtils.ErrRequiredImportFailed)))
}

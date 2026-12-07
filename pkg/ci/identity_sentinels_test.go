package ci_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/ci"
	cfg "github.com/cloudposse/atmos/pkg/config"
)

// TestIdentitySentinelsMatchConfig keeps the identity flag values pkg/ci mirrors
// (it cannot import pkg/config) in step with their definitions.
func TestIdentitySentinelsMatchConfig(t *testing.T) {
	assert.Equal(t, cfg.IdentityFlagDisabledValue, ci.IdentitySentinelsForTest.Disabled)
	assert.Equal(t, cfg.IdentityFlagSelectValue, ci.IdentitySentinelsForTest.Select)
}

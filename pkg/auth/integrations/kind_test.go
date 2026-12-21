package integrations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestRequireKind(t *testing.T) {
	configured := map[string]schema.Integration{
		"dev/eks": {Kind: KindAWSEKS, Via: &schema.IntegrationVia{Identity: "dev"}},
		"dev/ecr": {Kind: KindAWSECR, Via: &schema.IntegrationVia{Identity: "dev"}},
	}

	t.Run("matching kind returns the integration", func(t *testing.T) {
		integration, err := RequireKind(configured, "dev/eks", KindAWSEKS)
		require.NoError(t, err)
		require.NotNil(t, integration)
		assert.Equal(t, KindAWSEKS, integration.Kind)
		assert.Equal(t, "dev", integration.Via.Identity)
	})

	t.Run("other kind is rejected", func(t *testing.T) {
		integration, err := RequireKind(configured, "dev/ecr", KindAWSEKS)
		require.Error(t, err)
		assert.Nil(t, integration)
		assert.ErrorIs(t, err, errUtils.ErrIntegrationWrongKind)
	})

	t.Run("unknown name is not found", func(t *testing.T) {
		_, err := RequireKind(configured, "missing", KindAWSEKS)
		require.Error(t, err)
		assert.ErrorIs(t, err, errUtils.ErrIntegrationNotFound)
		assert.Contains(t, err.Error(), "missing")
	})

	t.Run("nil map is not found", func(t *testing.T) {
		_, err := RequireKind(nil, "dev/eks", KindAWSEKS)
		assert.ErrorIs(t, err, errUtils.ErrIntegrationNotFound)
	})
}

package authbridge

import (
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestEnvDeliveryRejectsProfileFallback(t *testing.T) {
	auth := &schema.AuthContext{AWS: &schema.AWSAuthContext{Profile: "deploy", EnvDelivery: true}}
	_, err := NewResolvedContext(auth).ResolveAWSAuthContext(t.Context(), "deploy")
	require.ErrorIs(t, err, errUtils.ErrUnsupportedEnvDelivery)
	require.ErrorContains(t, err, "deploy")
}

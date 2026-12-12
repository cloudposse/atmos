package terraform

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestTerraformPlanDiff_AuthenticatesBeforeProcessingStacks(t *testing.T) {
	ctrl := gomock.NewController(t)
	host := NewMockOperationServices(ctrl)
	manager := types.NewMockAuthManager(ctrl)
	processErr := errors.New("stop after process stacks")
	info := &schema.ConfigAndStacksInfo{ComponentFromArg: "example", Stack: "prod", Identity: "ci"}

	gomock.InOrder(
		host.EXPECT().SetupTerraformAuth(gomock.Any(), gomock.Any()).Return(manager, nil),
		host.EXPECT().ProcessStacks(gomock.Any(), gomock.Any(), true, true, true, gomock.Any(), auth.AuthManager(manager)).
			Return(schema.ConfigAndStacksInfo{}, processErr),
	)

	err := NewOperations(host).TerraformPlanDiff(&schema.AtmosConfiguration{}, info)
	require.ErrorIs(t, err, processErr)
}

func TestTerraformPlanDiff_AuthenticationError(t *testing.T) {
	host := NewMockOperationServices(gomock.NewController(t))
	authErr := errors.New("login failed")
	host.EXPECT().SetupTerraformAuth(gomock.Any(), gomock.Any()).Return(nil, authErr)

	err := NewOperations(host).TerraformPlanDiff(&schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{ComponentFromArg: "example", Stack: "prod"})
	require.ErrorIs(t, err, authErr)
	assert.Contains(t, err.Error(), "authenticate for plan-diff")
}

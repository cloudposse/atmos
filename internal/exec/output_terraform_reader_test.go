package exec

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	terraformcomponent "github.com/cloudposse/atmos/pkg/component/terraform"
	"github.com/cloudposse/atmos/pkg/schema"
)

func terraformOutputRequest() *output.Request {
	return &output.Request{
		Ref:         output.ComponentRef{Component: "vpc", Stack: "prod"},
		Function:    "!stack.output vpc vpc_id",
		AtmosConfig: &schema.AtmosConfiguration{},
	}
}

func useStateGetter(t *testing.T, getter terraformcomponent.TerraformStateGetter) {
	t.Helper()
	original := stateGetter
	stateGetter = getter
	t.Cleanup(func() { stateGetter = original })
}

func TestTerraformOutputReader_Read(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTerraformStateGetter(ctrl)
	useStateGetter(t, getter)

	getter.EXPECT().
		GetState(gomock.Any(), "!stack.output vpc vpc_id", "prod", "vpc", terraformcomponent.TerraformAllOutputsExpression, false, gomock.Any(), gomock.Any(), gomock.Any()).
		Return(map[string]any{"vpc_id": "vpc-1", "subnets": []any{"a", "b"}}, nil)

	set, err := terraformOutputReader{}.Read(context.Background(), terraformOutputRequest())
	require.NoError(t, err)

	vpc, err := set.Get("vpc_id")
	require.NoError(t, err)
	assert.Equal(t, "vpc-1", vpc)
	assert.Equal(t, []string{"subnets", "vpc_id"}, set.Keys())
	assert.Equal(t, "terraform", set.Type)

	_, err = set.Get("nope")
	require.ErrorIs(t, err, errUtils.ErrOutputKeyNotFound)
}

func TestTerraformOutputReader_StateNotProvisioned(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTerraformStateGetter(ctrl)
	useStateGetter(t, getter)
	getter.EXPECT().GetState(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, errUtils.ErrTerraformStateNotProvisioned)

	_, err := terraformOutputReader{}.Read(context.Background(), terraformOutputRequest())
	require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
}

// Negative path: a backend or authentication failure is never reported as "no output".
func TestTerraformOutputReader_BackendFailureIsNotNoOutput(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTerraformStateGetter(ctrl)
	useStateGetter(t, getter)
	boom := errors.New("access denied to backend")
	getter.EXPECT().GetState(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil, boom)

	_, err := terraformOutputReader{}.Read(context.Background(), terraformOutputRequest())
	require.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
}

func TestTerraformOutputReader_RegisteredAndContract(t *testing.T) {
	reader, err := output.Default().ReaderFor("terraform")
	require.NoError(t, err)
	assert.Equal(t, "terraform", reader.Contract().Type)
}

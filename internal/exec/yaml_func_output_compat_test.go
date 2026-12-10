package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/component/output"
	terraformcomponent "github.com/cloudposse/atmos/pkg/component/terraform"
	"github.com/cloudposse/atmos/pkg/schema"
)

// For a Terraform source, `!stack.output` and `!terraform.state` give the same value, and the existing
// function keeps its behavior (FR-012, SC-004).
func TestProcessTagOutput_MatchesTerraformStateForTerraformSource(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTerraformStateGetter(ctrl)
	useStateGetter(t, getter)

	outputs := map[string]any{"vpc_id": "vpc-1"}
	getter.EXPECT().
		GetState(gomock.Any(), gomock.Any(), "prod", "vpc", terraformcomponent.TerraformAllOutputsExpression, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(outputs, nil).AnyTimes()
	getter.EXPECT().
		GetState(gomock.Any(), gomock.Any(), "prod", "vpc", "vpc_id", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return("vpc-1", nil).AnyTimes()

	// Use the real Terraform reader with a stubbed source loader.
	reader, err := outputRegistry.ReaderFor("terraform")
	require.NoError(t, err)
	useOutputFixture(t, "terraform", reader)

	viaState, err := processTagTerraformState(&schema.AtmosConfiguration{}, "!terraform.state vpc prod vpc_id", "prod", nil)
	require.NoError(t, err)
	viaOutput, err := processTagOutputWithContext(&schema.AtmosConfiguration{}, "!stack.output vpc prod vpc_id", "prod", nil, nil)
	require.NoError(t, err)

	assert.Equal(t, "vpc-1", viaState)
	assert.Equal(t, viaState, viaOutput)
}

// A reader and a source that read each other form a cycle. The error names the components (edge case).
func TestProcessTagOutput_DetectsACycle(t *testing.T) {
	ctrl := gomock.NewController(t)
	useOutputFixture(t, "container", output.NewMockReader(ctrl))

	ctx := GetOrCreateResolutionContext()
	atmosConfig := &schema.AtmosConfiguration{}
	require.NoError(t, ctx.Push(atmosConfig, DependencyNode{
		Component: "app-image", Stack: "prod", FunctionType: "output", FunctionCall: "!stack.output app-image digest",
	}))
	defer ctx.Pop(atmosConfig)

	_, err := processTagOutputWithContext(atmosConfig, "!stack.output app-image digest", "prod", ctx, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "app-image")
}

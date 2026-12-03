package cloudformation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestRenderOutputsSummary_KeyCollisionFails verifies that `atmos aws cloudformation output` fails, and prints
// nothing, when --uppercase maps two Outputs to the same name. The JSON path has its own encoder, so it is covered
// separately from the shared formatter path (issue #3812).
func TestRenderOutputsSummary_KeyCollisionFails(t *testing.T) {
	disableOutputMasking(t)

	// CloudFormation Output keys are case-sensitive, so `VpcId` and `VPCId` can both exist.
	outputs := map[string]any{"VpcId": "vpc-1", "VPCId": "vpc-2"}

	for _, format := range []string{"json", "env", "yaml"} {
		t.Run(format, func(t *testing.T) {
			var err error
			out := captureStdout(t, func() {
				err = renderOutputsSummary(outputs, map[string]any{"format": format, "uppercase": true})
			})
			require.ErrorIs(t, err, errUtils.ErrOutputKeyCollision)
			// Valid flags that make Outputs collide are not reported as an invalid flag.
			assert.NotErrorIs(t, err, errUtils.ErrInvalidFlag)
			assert.Contains(t, err.Error(), `"VPCId" and "VpcId" both become "VPCID"`)
			assert.Empty(t, out)
		})
	}
}

// TestRenderOutputsSummary_UppercaseWithoutCollision verifies that distinct Output keys still render with --uppercase
// on the JSON path (negative case for the collision check).
func TestRenderOutputsSummary_UppercaseWithoutCollision(t *testing.T) {
	disableOutputMasking(t)

	out := captureStdout(t, func() {
		require.NoError(t, renderOutputsSummary(map[string]any{"VpcId": "vpc-1", "SubnetId": "subnet-1"},
			map[string]any{"format": "json", "uppercase": true}))
	})
	assert.JSONEq(t, `{"VPCID": "vpc-1", "SUBNETID": "subnet-1"}`, out)
}

package cloudformation

import (
	"context"
	"encoding/json"
	"testing"

	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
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

// runBulkOutputNode runs one component of a bulk `output` run against a stack holding outputs and returns its error
// and anything it printed.
func runBulkOutputNode(t *testing.T, flags map[string]any, stack, component string, outputs map[string]string) (string, error) {
	t.Helper()
	client := NewMockCloudFormationClient(gomock.NewController(t))
	expectStackWithStatus(client, cfntypes.StackStatusCreateComplete, outputs)
	octx := &opContext{Ctx: context.Background(), Flags: flags, Info: &schema.ConfigAndStacksInfo{Stack: stack, ComponentFromArg: component}}
	var err error
	stdout := captureStdout(t, func() {
		_, err = runOutputOperation(octx, client, &stackSpec{StackName: stack + "-" + component}, map[string]any{})
	})
	return stdout, err
}

// TestBulkOutput_StructuredFormatsApplyUppercase verifies that a bulk json/yaml run applies --uppercase to each
// component's outputs in the aggregated document, as a single-component run does. Before, the bulk collector wrote
// the raw outputs and ignored the flag.
func TestBulkOutput_StructuredFormatsApplyUppercase(t *testing.T) {
	disableOutputMasking(t)

	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			flags, collector, err := withBulkOutputCollector(OperationOutput, map[string]any{"format": format, "uppercase": true})
			require.NoError(t, err)
			require.NotNil(t, collector)

			for _, node := range []struct{ stack, component, key, value string }{
				{"dev", "vpc", "VpcId", "vpc-1"},
				{"prod", "vpc", "SubnetId", "subnet-1"},
			} {
				stdout, runErr := runBulkOutputNode(t, flags, node.stack, node.component, map[string]string{node.key: node.value})
				require.NoError(t, runErr)
				assert.Empty(t, stdout)
			}

			stdout := captureStdout(t, func() { require.NoError(t, collector.flush()) })
			var doc map[string]map[string]map[string]string
			if format == "json" {
				require.NoError(t, json.Unmarshal([]byte(stdout), &doc), stdout)
			} else {
				require.NoError(t, yaml.Unmarshal([]byte(stdout), &doc), stdout)
			}
			// Stack and component names are structure, not output keys, so they are not uppercased.
			assert.Equal(t, map[string]map[string]map[string]string{
				"dev":  {"vpc": {"VPCID": "vpc-1"}},
				"prod": {"vpc": {"SUBNETID": "subnet-1"}},
			}, doc)
		})
	}
}

// TestBulkOutput_StructuredFormatsFailOnCollision verifies that a bulk json/yaml run fails on a component whose
// outputs collide under --uppercase, and that nothing is printed: the aggregated document is only written after
// every component succeeds.
func TestBulkOutput_StructuredFormatsFailOnCollision(t *testing.T) {
	disableOutputMasking(t)

	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			flags, collector, err := withBulkOutputCollector(OperationOutput, map[string]any{"format": format, "uppercase": true})
			require.NoError(t, err)

			stdout, runErr := runBulkOutputNode(t, flags, "dev", "ok", map[string]string{"VpcId": "vpc-1"})
			require.NoError(t, runErr)
			assert.Empty(t, stdout)

			stdout, runErr = runBulkOutputNode(t, flags, "dev", "clash", map[string]string{"VpcId": "vpc-1", "VPCId": "vpc-2"})
			require.ErrorIs(t, runErr, errUtils.ErrOutputKeyCollision)
			assert.Contains(t, runErr.Error(), `"VPCId" and "VpcId" both become "VPCID"`)
			assert.Empty(t, stdout)
			assert.NotContains(t, collector.docs["dev"], "clash", "a colliding component is not recorded")
		})
	}
}

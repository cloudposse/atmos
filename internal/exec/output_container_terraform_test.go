package exec

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/component/output"
)

// A Terraform component reads the image and digest of a container component from its registry.
// The registry is a fake, so the test makes no network call (quickstart steps 1 and 2).
func TestDescribeComponent_TerraformReadsContainerOutputs(t *testing.T) {
	t.Chdir("../../tests/fixtures/scenarios/output-container-to-terraform")
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	ctrl := gomock.NewController(t)
	reader := output.NewMockReader(ctrl)
	reader.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req *output.Request) (output.Set, error) {
			// The request carries the source component's real section from the stack.
			assert.Equal(t, "registry.example.com/app:1.2", req.Section["image"])
			return containerSet(req.Ref), nil
		}).Times(1)
	useOutputFixture(t, "container", reader)
	// The fixture's source is a real container component, so describe the real source.
	describeOutputSource = describeSourceComponent

	describe := func() map[string]any {
		got, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
			Component:            "app",
			Stack:                "prod",
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
		require.NoError(t, err)
		return got
	}

	got := describe()
	vars, ok := got["vars"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "registry/app:1.2", vars["image"])
	assert.Equal(t, "sha256:abc", vars["image_digest"])

	// A second read in the same command asks the registry once (the mock allows one call).
	again := describe()
	assert.Equal(t, vars["image_digest"], again["vars"].(map[string]any)["image_digest"])
}

// `--skip=stack.output` and `--process-functions=false` make no registry call and leave the call text,
// as they do for every other function (SC-009).
func TestDescribeComponent_NoRegistryCallWhenTheFunctionIsSkipped(t *testing.T) {
	t.Chdir("../../tests/fixtures/scenarios/output-container-to-terraform")
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	ctrl := gomock.NewController(t)
	reader := output.NewMockReader(ctrl) // Any call fails the test.
	useOutputFixture(t, "container", reader)
	describeOutputSource = describeSourceComponent
	for name, params := range map[string]ExecuteDescribeComponentParams{
		"skip":                  {Component: "app", Stack: "prod", ProcessTemplates: true, ProcessYamlFunctions: true, Skip: []string{"stack.output"}},
		"process-functions off": {Component: "app", Stack: "prod", ProcessTemplates: true, ProcessYamlFunctions: false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ExecuteDescribeComponent(&params)
			require.NoError(t, err)
			vars := got["vars"].(map[string]any)
			assert.Contains(t, vars["image"], "app-image image")
			assert.NotEqual(t, "sha256:abc", vars["image_digest"])
		})
	}
}

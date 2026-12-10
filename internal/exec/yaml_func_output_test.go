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
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// useOutputFixture swaps the registry, the source loader and the cache for the test and restores them.
func useOutputFixture(t *testing.T, componentType string, reader output.Reader) {
	t.Helper()

	registry := output.NewRegistry()
	registry.Register(componentType, reader)

	oldRegistry, oldSource := outputRegistry, describeOutputSource
	outputRegistry = registry
	describeOutputSource = func(_ *schema.AtmosConfiguration, _ output.ComponentRef, _ *schema.ConfigAndStacksInfo) (map[string]any, string, error) {
		return map[string]any{"image": "registry/app:1.2"}, componentType, nil
	}
	resetOutputCache()
	t.Cleanup(func() {
		outputRegistry, describeOutputSource = oldRegistry, oldSource
		resetOutputCache()
	})
}

func containerSet(ref output.ComponentRef) output.Set {
	return output.Set{
		Component: ref.Component,
		Stack:     ref.Stack,
		Values: map[string]output.Value{
			"image":  {Value: "registry/app:1.2", Kind: output.KeyIdentifying},
			"digest": {Value: "sha256:abc", Kind: output.KeyIdentifying},
			"commit": {Kind: output.KeyMetadata, Empty: true},
		},
	}
}

func TestProcessTagOutput(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		readErr   error
		want      any
		wantErr   error
		wantInMsg string
		wantRef   output.ComponentRef
	}{
		{name: "key in the current stack", input: "!stack.output app-image digest", want: "sha256:abc", wantRef: output.ComponentRef{Component: "app-image", Stack: "prod"}},
		{name: "key in a named stack", input: "!stack.output app-image dev image", want: "registry/app:1.2", wantRef: output.ComponentRef{Component: "app-image", Stack: "dev"}},
		{
			name: "unknown key names the key and the published keys", input: "!stack.output app-image nope",
			wantErr: errUtils.ErrOutputKeyNotFound, wantInMsg: "commit, digest, image",
		},
		{name: "empty metadata key fails", input: "!stack.output app-image commit", wantErr: errUtils.ErrOutputMetadataEmpty},
		{name: "source with no output", input: "!stack.output app-image digest", readErr: errUtils.ErrOutputNotFound, wantErr: errUtils.ErrOutputNotFound},
		{name: "lookup failure carries the cause", input: "!stack.output app-image digest", readErr: errors.New("registry unreachable"), wantInMsg: "registry unreachable"},
		{name: "missing arguments", input: "!stack.output app-image", wantInMsg: "requires 2 or 3 arguments"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			reader := output.NewMockReader(ctrl)
			useOutputFixture(t, "container", reader)

			reader.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ context.Context, req *output.Request) (output.Set, error) {
					if tt.wantRef != (output.ComponentRef{}) {
						assert.Equal(t, tt.wantRef, req.Ref)
					}
					if tt.readErr != nil {
						return output.Set{}, tt.readErr
					}
					return containerSet(req.Ref), nil
				}).AnyTimes()

			got, err := processTagOutputWithContext(&schema.AtmosConfiguration{}, tt.input, "prod", nil, nil)

			if tt.wantErr != nil || tt.wantInMsg != "" {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}
				if tt.wantInMsg != "" {
					assert.Contains(t, err.Error(), tt.wantInMsg)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A Terraform run drops the cached lookup of its component, so a reader later in the same command
// sees the new value (FR-008b). A run of another component leaves the entry alone.
func TestTerraformRunInvalidatesOutputCache(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := output.NewMockReader(ctrl)
	useOutputFixture(t, "terraform", reader)
	reader.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req *output.Request) (output.Set, error) { return containerSet(req.Ref), nil },
	).Times(2)

	read := func() {
		_, err := processTagOutputWithContext(&schema.AtmosConfiguration{}, "!stack.output vpc image", "prod", nil, nil)
		require.NoError(t, err)
	}
	read()

	// Negative path: a run of another component keeps the cached lookup.
	invalidateComponentFuncCache(&schema.ConfigAndStacksInfo{ComponentFromArg: "other", Stack: "prod"})
	read() // Still cached: the second Read call has not happened.

	invalidateComponentFuncCache(&schema.ConfigAndStacksInfo{ComponentFromArg: "vpc", Stack: "prod"})
	read() // The second Read call.
}

// A Terraform component's vars read the image and digest of a container component through the full
// YAML function pipeline, not only the handler. This is the chain that the feature exists for.
func TestProcessCustomYamlTags_TerraformReadsContainerOutputs(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := output.NewMockReader(ctrl)
	useOutputFixture(t, "container", reader)
	reader.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req *output.Request) (output.Set, error) { return containerSet(req.Ref), nil },
	).Times(1)

	input := schema.AtmosSectionMapType{
		"vars": map[string]any{
			"image":        yamlsource.Source{Tag: "!stack.output", Argument: "app-image image"}.Encode(),
			"image_digest": yamlsource.Source{Tag: "!stack.output", Argument: "app-image prod digest"}.Encode(),
			"plain":        "unchanged",
		},
	}

	got, err := ProcessCustomYamlTags(&schema.AtmosConfiguration{}, input, "prod", nil, nil)
	require.NoError(t, err)

	vars, ok := got["vars"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "registry/app:1.2", vars["image"])
	assert.Equal(t, "sha256:abc", vars["image_digest"])
	assert.Equal(t, "unchanged", vars["plain"])

	// Negative path: `--skip=stack.output` leaves the call text, and the reader is not asked again.
	skipped, err := ProcessCustomYamlTags(&schema.AtmosConfiguration{}, input, "prod", []string{"stack.output"}, nil)
	require.NoError(t, err)
	assert.Contains(t, skipped["vars"].(map[string]any)["image"], "app-image image")
	assert.NotEqual(t, "registry/app:1.2", skipped["vars"].(map[string]any)["image"])
}

func TestProcessTagOutput_UnregisteredType(t *testing.T) {
	ctrl := gomock.NewController(t)
	useOutputFixture(t, "container", output.NewMockReader(ctrl))
	describeOutputSource = func(*schema.AtmosConfiguration, output.ComponentRef, *schema.ConfigAndStacksInfo) (map[string]any, string, error) {
		return nil, "ansible", nil
	}

	_, err := processTagOutputWithContext(&schema.AtmosConfiguration{}, "!stack.output job x", "prod", nil, nil)
	require.ErrorIs(t, err, errUtils.ErrOutputReaderNotFound)
}

func TestProcessTagOutput_SourceNotFound(t *testing.T) {
	ctrl := gomock.NewController(t)
	useOutputFixture(t, "container", output.NewMockReader(ctrl))
	describeOutputSource = func(*schema.AtmosConfiguration, output.ComponentRef, *schema.ConfigAndStacksInfo) (map[string]any, string, error) {
		return nil, "", errUtils.ErrOutputComponentNotFound
	}

	_, err := processTagOutputWithContext(&schema.AtmosConfiguration{}, "!stack.output ghost x", "prod", nil, nil)
	require.ErrorIs(t, err, errUtils.ErrOutputComponentNotFound)
}

// Two readers of one source in one command make one lookup, and Invalidate forces a new one (FR-008b).
func TestProcessTagOutput_OneLookupPerCommand(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := output.NewMockReader(ctrl)
	useOutputFixture(t, "container", reader)

	reader.EXPECT().Read(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req *output.Request) (output.Set, error) { return containerSet(req.Ref), nil },
	).Times(2)

	read := func() {
		got, err := processTagOutputWithContext(&schema.AtmosConfiguration{}, "!stack.output app-image image", "prod", nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "registry/app:1.2", got)
	}
	read()
	read() // Served from the cache: no second Read call yet.

	InvalidateComponentOutput("app-image", "prod")
	read() // The second Read call.
}

// `!output` never shipped. The function is `!stack.output` only, and the old name is not an alias.
func TestStackOutputIsTheOnlyName(t *testing.T) {
	assert.Equal(t, "!stack.output", u.AtmosYamlFuncOutput)
	assert.True(t, matchesPrefix("!stack.output app-image digest", u.AtmosYamlFuncOutput, nil))
	assert.False(t, matchesPrefix("!output app-image digest", u.AtmosYamlFuncOutput, nil), "the old name is not an alias")
}

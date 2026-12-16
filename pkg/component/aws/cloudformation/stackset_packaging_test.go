package cloudformation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci/artifact"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// stackSetContext declares one StackSet target and the given aws/s3 targets.
func stackSetContext(s3Targets map[string]any, stackSetTarget map[string]any) *opContext {
	targets := map[string]any{"multi": stackSetTarget}
	for name, block := range s3Targets {
		targets[name] = block
	}
	return &opContext{Ctx: context.Background(), AtmosConfig: &schema.AtmosConfiguration{}, Info: &schema.ConfigAndStacksInfo{
		Stack: "dev", ComponentFromArg: "vpc",
		ComponentSection: map[string]any{cfg.ProvisionSectionName: map[string]any{"targets": targets}},
	}, Flags: map[string]any{}}
}

func s3Target(bucket string) map[string]any {
	return map[string]any{"kind": kindAwsS3, "bucket": bucket, "region": "us-east-1"}
}

// expectStackSetTemplate expects the StackSet API call for operation and checks
// it carries exactly one of TemplateBody and TemplateURL.
func expectStackSetTemplate(t *testing.T, client *MockCloudFormationClient, operation Operation, wantURLPrefix, wantBody string) {
	t.Helper()
	check := func(body, url *string) {
		if wantURLPrefix != "" {
			assert.Nil(t, body)
			require.NotNil(t, url)
			assert.True(t, strings.HasPrefix(*url, wantURLPrefix), *url)
			return
		}
		assert.Nil(t, url)
		require.NotNil(t, body)
		assert.Equal(t, wantBody, *body)
	}
	if operation == OperationStackSetCreate {
		client.EXPECT().CreateStackSet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, in *cloudformation.CreateStackSetInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackSetOutput, error) {
			check(in.TemplateBody, in.TemplateURL)
			return &cloudformation.CreateStackSetOutput{}, nil
		})
		return
	}
	client.EXPECT().UpdateStackSet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, in *cloudformation.UpdateStackSetInput, _ ...func(*cloudformation.Options)) (*cloudformation.UpdateStackSetOutput, error) {
		check(in.TemplateBody, in.TemplateURL)
		return &cloudformation.UpdateStackSetOutput{OperationId: awsString("op-1")}, nil
	})
	client.EXPECT().DescribeStackSetOperation(gomock.Any(), gomock.Any()).Return(&cloudformation.DescribeStackSetOperationOutput{
		StackSetOperation: &cfntypes.StackSetOperation{Status: cfntypes.StackSetOperationStatusSucceeded},
	}, nil)
}

// StackSet create/update package a template over the inline limit and send
// TemplateURL; a template within the limit is still sent inline.
func TestStackSetTemplatePackaging(t *testing.T) {
	for _, operation := range []Operation{OperationStackSetCreate, OperationStackSetUpdate} {
		for _, mode := range []string{"inline", "large", "named-packaging"} {
			t.Run(string(operation)+"/"+mode, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				client := NewMockCloudFormationClient(ctrl)
				spec := &stackSpec{StackName: "vpc", TemplateBody: strings.Repeat("a", templateInlineSizeLimit)}
				octx := stackSetContext(map[string]any{"artifacts": s3Target("templates")}, map[string]any{"kind": kindAwsStackSet})
				wantURL := ""
				if mode != "inline" {
					spec.TemplateBody += "a"
					backend := artifact.NewMockBackend(ctrl)
					stubNewS3Backend(t, backend, nil)
					backend.EXPECT().Upload(gomock.Any(), gomock.Any(), gomock.Any(), int64(len(spec.TemplateBody)), gomock.Any()).Return(nil)
					wantURL = "https://templates.s3.us-east-1.amazonaws.com/"
				}
				if mode == "named-packaging" {
					// With several S3 targets the StackSet target names its bucket.
					octx = stackSetContext(map[string]any{"artifacts": s3Target("templates"), "other": s3Target("other")},
						map[string]any{"kind": kindAwsStackSet, "packaging": "artifacts"})
				}
				expectStackSetTemplate(t, client, operation, wantURL, spec.TemplateBody)

				summary, err := operationHandlers[operation](octx, client, spec, map[string]any{})
				require.NoError(t, err)
				if mode == "inline" {
					assert.NotContains(t, summary, "package_url")
					return
				}
				assert.Equal(t, spec.TemplateURL, summary["package_url"])
			})
		}
	}
}

// A packaging failure stops before any StackSet API call.
func TestStackSetTemplatePackagingErrors(t *testing.T) {
	tests := []struct {
		name    string
		s3      map[string]any
		target  map[string]any
		upload  error
		wantErr error
	}{
		{name: "no s3 target", target: map[string]any{"kind": kindAwsStackSet}, wantErr: errUtils.ErrInvalidAwsCloudFormationSettings},
		{name: "ambiguous s3 targets", s3: map[string]any{"a": s3Target("a"), "b": s3Target("b")}, target: map[string]any{"kind": kindAwsStackSet}, wantErr: errUtils.ErrInvalidAwsCloudFormationSettings},
		{name: "upload failure", s3: map[string]any{"artifacts": s3Target("templates")}, target: map[string]any{"kind": kindAwsStackSet}, upload: errors.New("denied")},
		{name: "missing stackset target", s3: map[string]any{"artifacts": s3Target("templates")}, wantErr: errUtils.ErrInvalidAwsCloudFormationSettings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			client := NewMockCloudFormationClient(ctrl)
			octx := stackSetContext(tt.s3, tt.target)
			if tt.target == nil {
				delete(octx.Info.ComponentSection[cfg.ProvisionSectionName].(map[string]any)["targets"].(map[string]any), "multi")
			}
			if tt.upload != nil {
				backend := artifact.NewMockBackend(ctrl)
				stubNewS3Backend(t, backend, nil)
				backend.EXPECT().Upload(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.upload)
			}
			spec := &stackSpec{StackName: "vpc", TemplateBody: strings.Repeat("a", templateInlineSizeLimit+1)}

			_, err := operationHandlers[OperationStackSetCreate](octx, client, spec, map[string]any{})
			require.Error(t, err)
			assert.Empty(t, spec.TemplateURL)
			if tt.upload != nil {
				assert.ErrorIs(t, err, tt.upload)
			} else {
				assert.ErrorIs(t, err, tt.wantErr)
			}
		})
	}
}

// An already-packaged template keeps its URL and is not uploaded again.
func TestPrepareStackSetTemplate_AlreadyPackaged(t *testing.T) {
	octx := stackSetContext(nil, map[string]any{"kind": kindAwsStackSet})
	spec := &stackSpec{StackName: "vpc", TemplateBody: strings.Repeat("a", templateInlineSizeLimit+1), TemplateURL: "https://example/template.yaml"}
	ssCfg, err := prepareStackSetTemplate(octx, spec, map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, "multi", ssCfg.Name)
	assert.Nil(t, stackSetTemplateBody(spec))
}

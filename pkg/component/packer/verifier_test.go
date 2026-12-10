package packer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

type fakeEC2 struct {
	images map[string]ec2types.ImageState
	err    error
	asked  []string
}

func (f *fakeEC2) DescribeImages(_ context.Context, in *ec2.DescribeImagesInput, _ ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	f.asked = append(f.asked, in.ImageIds...)
	if f.err != nil {
		return nil, f.err
	}
	var out ec2.DescribeImagesOutput
	for _, id := range in.ImageIds {
		if state, ok := f.images[id]; ok {
			out.Images = append(out.Images, ec2types.Image{ImageId: &id, State: state})
		}
	}
	return &out, nil
}

func awsWith(api *fakeEC2, regions *[]string) *awsVerifier {
	return &awsVerifier{client: func(_ context.Context, region string) (describeImagesAPI, error) {
		if regions != nil {
			*regions = append(*regions, region)
		}
		return api, nil
	}}
}

func TestAWSVerifier(t *testing.T) {
	t.Run("every region of the artifact is checked", func(t *testing.T) {
		api := &fakeEC2{images: map[string]ec2types.ImageState{"ami-1": ec2types.ImageStateAvailable, "ami-2": ec2types.ImageStateAvailable}}
		var regions []string

		err := awsWith(api, &regions).Verify(context.Background(), Artifact{ID: "us-east-1:ami-1,eu-west-1:ami-2", BuilderType: "amazon-ebs"})

		require.NoError(t, err)
		assert.Equal(t, []string{"us-east-1", "eu-west-1"}, regions)
		assert.Equal(t, []string{"ami-1", "ami-2"}, api.asked)
	})
	t.Run("a missing image is not found", func(t *testing.T) {
		err := awsWith(&fakeEC2{}, nil).Verify(context.Background(), Artifact{ID: "us-east-1:ami-gone", BuilderType: "amazon-ebs"})
		require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
	})
	t.Run("the AWS not-found error code is not found", func(t *testing.T) {
		api := &fakeEC2{err: &smithy.GenericAPIError{Code: "InvalidAMIID.NotFound", Message: "gone"}}
		err := awsWith(api, nil).Verify(context.Background(), Artifact{ID: "us-east-1:ami-gone", BuilderType: "amazon-ebs"})
		require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
	})
	t.Run("another AWS failure is returned as it is", func(t *testing.T) {
		boom := errors.New("throttled")
		err := awsWith(&fakeEC2{err: boom}, nil).Verify(context.Background(), Artifact{ID: "us-east-1:ami-1", BuilderType: "amazon-ebs"})
		require.ErrorIs(t, err, boom)
		assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound, "a failure is not a missing artifact")
	})
	t.Run("an image that is not available is not found", func(t *testing.T) {
		api := &fakeEC2{images: map[string]ec2types.ImageState{"ami-1": ec2types.ImageStateFailed}}
		err := awsWith(api, nil).Verify(context.Background(), Artifact{ID: "us-east-1:ami-1", BuilderType: "amazon-ebs"})
		require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
	})
	t.Run("a malformed artifact ID is an invalid component", func(t *testing.T) {
		for _, id := range []string{"ami-1", "us-east-1:vol-1", ":ami-1"} {
			err := awsWith(&fakeEC2{}, nil).Verify(context.Background(), Artifact{ID: id, BuilderType: "amazon-ebs"})
			require.ErrorIs(t, err, errUtils.ErrInvalidComponent, id)
		}
	})
}

func TestDispatchVerifier(t *testing.T) {
	t.Run("an amazon builder uses the AWS verifier", func(t *testing.T) {
		v, ok := verifierFor("amazon-ebssurrogate")
		require.True(t, ok)
		assert.IsType(t, &awsVerifier{}, v)
	})
	t.Run("a builder with no lookup fails and names the builder", func(t *testing.T) {
		err := dispatchVerifier{}.Verify(context.Background(), Artifact{ID: "img-1", BuilderType: "googlecompute"})

		require.ErrorIs(t, err, errUtils.ErrOutputUnsupportedBuilder)
		formatted := errUtils.Format(err, errUtils.FormatterConfig{})
		assert.Contains(t, formatted, "googlecompute")
		assert.Contains(t, formatted, "amazon-")
	})
	t.Run("the longest prefix wins and a later registration replaces", func(t *testing.T) {
		short, long := &fakeVerifier{}, &fakeVerifier{}
		RegisterVerifier("zzz-", short)
		RegisterVerifier("zzz-special", long)
		t.Cleanup(func() {
			verifiersMu.Lock()
			delete(verifiers, "zzz-")
			delete(verifiers, "zzz-special")
			verifiersMu.Unlock()
		})

		require.NoError(t, dispatchVerifier{}.Verify(context.Background(), Artifact{ID: "x", BuilderType: "zzz-special-1"}))
		require.NoError(t, dispatchVerifier{}.Verify(context.Background(), Artifact{ID: "y", BuilderType: "zzz-other"}))

		assert.Equal(t, "x", long.called)
		assert.Equal(t, "y", short.called)
	})
	t.Run("an hcp_packer declaration uses the HCP verifier", func(t *testing.T) {
		hcp := &fakeVerifier{}
		RegisterVerifier(builderHCP, hcp)
		t.Cleanup(func() { RegisterVerifier(builderHCP, &hcpVerifier{}) })

		err := dispatchVerifier{}.Verify(context.Background(), Artifact{ID: "ami-1", BuilderType: "googlecompute", HCP: &HCPRef{Bucket: "b", Channel: "c"}})

		require.NoError(t, err)
		assert.Equal(t, "ami-1", hcp.called)
	})
}

func hcpServer(t *testing.T, channelStatus int, channelBody string) *hcpVerifier {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "client-1", r.Form.Get("client_id"))
		_, _ = w.Write([]byte(`{"access_token":"tok"}`))
	})
	mux.HandleFunc("/packer/2023-01-01/organizations/org-1/projects/proj-1/buckets/web/channels/prod", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer tok", r.Header.Get("Authorization"))
		w.WriteHeader(channelStatus)
		_, _ = w.Write([]byte(channelBody))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &hcpVerifier{apiBase: server.URL, tokenURL: server.URL + "/token", client: server.Client()}
}

func hcpEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HCP_CLIENT_ID", "client-1")
	t.Setenv("HCP_CLIENT_SECRET", "secret-1")
	t.Setenv("HCP_ORGANIZATION_ID", "org-1")
	t.Setenv("HCP_PROJECT_ID", "proj-1")
}

func TestHCPVerifier(t *testing.T) {
	artifact := Artifact{ID: "us-east-1:ami-77", BuilderType: "amazon-ebs", HCP: &HCPRef{Bucket: "web", Channel: "prod"}}

	t.Run("the channel publishes the artifact", func(t *testing.T) {
		hcpEnv(t)
		v := hcpServer(t, http.StatusOK, `{"channel":{"version":{"builds":[{"images":[{"region":"us-east-1","image_id":"ami-77"}]}]}}}`)
		require.NoError(t, v.Verify(context.Background(), artifact))
	})
	t.Run("the channel publishes another artifact", func(t *testing.T) {
		hcpEnv(t)
		v := hcpServer(t, http.StatusOK, `{"channel":{"version":{"builds":[{"images":[{"image_id":"ami-other"}]}]}}}`)
		require.ErrorIs(t, v.Verify(context.Background(), artifact), errUtils.ErrOutputNotFound)
	})
	t.Run("an unknown channel is not found", func(t *testing.T) {
		hcpEnv(t)
		v := hcpServer(t, http.StatusNotFound, `{}`)
		require.ErrorIs(t, v.Verify(context.Background(), artifact), errUtils.ErrOutputNotFound)
	})
	t.Run("another status is an error, not a missing artifact", func(t *testing.T) {
		hcpEnv(t)
		v := hcpServer(t, http.StatusInternalServerError, `{}`)
		err := v.Verify(context.Background(), artifact)
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
	})
	t.Run("no service principal fails to authenticate", func(t *testing.T) {
		t.Setenv("HCP_CLIENT_ID", "")
		t.Setenv("HCP_CLIENT_SECRET", "")
		t.Setenv("HCP_ORGANIZATION_ID", "org-1")
		t.Setenv("HCP_PROJECT_ID", "proj-1")
		require.ErrorIs(t, (&hcpVerifier{}).Verify(context.Background(), artifact), errUtils.ErrAuthenticationFailed)
	})
	t.Run("no organization fails to authenticate", func(t *testing.T) {
		hcpEnv(t)
		t.Setenv("HCP_ORGANIZATION_ID", "")
		require.ErrorIs(t, (&hcpVerifier{}).Verify(context.Background(), artifact), errUtils.ErrAuthenticationFailed)
	})
	t.Run("a bucket or channel is required", func(t *testing.T) {
		hcpEnv(t)
		err := (&hcpVerifier{}).Verify(context.Background(), Artifact{ID: "x", HCP: &HCPRef{Bucket: "web"}})
		require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	})
}

func TestContainsArtifact(t *testing.T) {
	doc := map[string]any{"a": []any{map[string]any{"image_id": "ami-1"}}, "n": 5}
	assert.True(t, containsArtifact(doc, "ami-1"))
	assert.True(t, containsArtifact(doc, "us-east-1:ami-1"))
	assert.False(t, containsArtifact(doc, "ami-2"))
}

func TestDeclaredHCP(t *testing.T) {
	assert.Nil(t, declaredHCP(map[string]any{}))
	got := declaredHCP(map[string]any{"output": map[string]any{"hcp_packer": map[string]any{"bucket": "web", "channel": "prod"}}})
	require.NotNil(t, got)
	assert.Equal(t, HCPRef{Bucket: "web", Channel: "prod"}, *got)
}

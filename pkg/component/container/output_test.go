package container

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
)

func outputRequest(section map[string]any) *output.Request {
	return &output.Request{Ref: output.ComponentRef{Component: "app-image", Stack: "prod"}, Section: section}
}

func TestOutputReader_Read(t *testing.T) {
	tests := []struct {
		name        string
		section     map[string]any
		info        ImageInfo
		inspectErr  error
		skipInspect bool
		wantErr     error
		wantInMsg   string
		check       func(t *testing.T, set output.Set)
	}{
		{
			name:    "all keys from the registry",
			section: map[string]any{"image": "registry/app:1.2"},
			info: ImageInfo{Digest: "sha256:abc", Labels: map[string]string{
				labelCreated: "2026-12-09T00:00:00Z", labelRevision: "deadbeef", labelVersion: "1.2",
			}},
			check: func(t *testing.T, set output.Set) {
				for key, want := range map[string]any{
					OutputKeyImage: "registry/app:1.2", OutputKeyDigest: "sha256:abc",
					OutputKeyBuiltAt: "2026-12-09T00:00:00Z", OutputKeyCommit: "deadbeef", OutputKeyTags: []string{"1.2"},
				} {
					got, err := set.Get(key)
					require.NoError(t, err, key)
					assert.Equal(t, want, got, key)
				}
			},
		},
		{
			// Identifying keys never fail because metadata is missing (FR-002b).
			name:    "image without labels keeps the identifying keys",
			section: map[string]any{"image": "registry/app:1.2"},
			info:    ImageInfo{Digest: "sha256:abc"},
			check: func(t *testing.T, set output.Set) {
				digest, err := set.Get(OutputKeyDigest)
				require.NoError(t, err)
				assert.Equal(t, "sha256:abc", digest)
				for _, key := range []string{OutputKeyBuiltAt, OutputKeyCommit, OutputKeyTags} {
					_, err := set.Get(key)
					require.ErrorIs(t, err, errUtils.ErrOutputMetadataEmpty, key)
				}
				assert.Equal(t, []string{"built_at", "commit", "digest", "image", "tags"}, set.Keys())
			},
		},
		{name: "no image declared", section: map[string]any{}, skipInspect: true, wantErr: errUtils.ErrOutputNotFound, wantInMsg: "image"},
		{name: "registry has no such image", section: map[string]any{"image": "registry/app:1.2"}, inspectErr: errUtils.ErrOutputNotFound, wantErr: errUtils.ErrOutputNotFound},
		{name: "registry unreachable is not reported as no output", section: map[string]any{"image": "registry/app:1.2"}, inspectErr: errors.New("connection refused"), wantInMsg: "connection refused"},
		{name: "registry returns no digest", section: map[string]any{"image": "registry/app:1.2"}, info: ImageInfo{}, wantErr: errUtils.ErrOutputNotFound, wantInMsg: "digest"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			inspector := NewMockImageInspector(ctrl)
			if !tt.skipInspect {
				inspector.EXPECT().Inspect(gomock.Any(), "registry/app:1.2", gomock.Nil()).Return(tt.info, tt.inspectErr)
			}

			set, err := NewOutputReader(inspector).Read(context.Background(), outputRequest(tt.section))

			if tt.wantErr != nil || tt.wantInMsg != "" {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				}
				if tt.wantInMsg != "" {
					assert.Contains(t, err.Error(), tt.wantInMsg)
				}
				if tt.inspectErr != nil && !errors.Is(tt.inspectErr, errUtils.ErrOutputNotFound) {
					assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
				}
				return
			}
			require.NoError(t, err)
			tt.check(t, set)
		})
	}
}

func TestOutputReader_Contract(t *testing.T) {
	contract := NewOutputReader(nil).Contract()
	assert.Equal(t, "container", contract.Type)
	assert.Equal(t, []string{"image", "digest"}, contract.Identifying)
	assert.Equal(t, []string{"built_at", "commit", "tags"}, contract.Metadata)
}

// The container type registers itself, so the generic function finds it.
func TestOutputReader_RegisteredForContainer(t *testing.T) {
	reader, err := output.Default().ReaderFor("container")
	require.NoError(t, err)
	assert.Equal(t, "container", reader.Contract().Type)
}

func TestClassifyRegistryError(t *testing.T) {
	notFound := &transport.Error{StatusCode: http.StatusNotFound}
	require.ErrorIs(t, classifyRegistryError("registry/app:1.2", notFound), errUtils.ErrOutputNotFound)

	// Negative path: an authentication failure is never reported as "no output".
	denied := &transport.Error{StatusCode: http.StatusUnauthorized}
	err := classifyRegistryError("registry/app:1.2", denied)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)

	other := errors.New("dial tcp: i/o timeout")
	assert.Equal(t, other, classifyRegistryError("registry/app:1.2", other))
}

func TestRegistryInspector_InvalidReference(t *testing.T) {
	_, err := registryInspector{}.Inspect(context.Background(), "not a valid reference!!", nil)
	require.ErrorIs(t, err, errUtils.ErrComponentConfigInvalid)
}

// A source component that declares `auth` is read with that identity's credentials, and the registry
// host comes from the image reference (FR-007d).
func TestOutputReader_UsesTheSourceIdentity(t *testing.T) {
	ctrl := gomock.NewController(t)
	inspector := NewMockImageInspector(ctrl)
	identity := authn.FromConfig(authn.AuthConfig{Username: "u", Password: "p"})

	var gotHost string
	reader := &outputReader{
		inspector: inspector,
		authenticate: func(_ context.Context, _ *output.Request, host string) (authn.Authenticator, error) {
			gotHost = host
			return identity, nil
		},
	}
	inspector.EXPECT().Inspect(gomock.Any(), "123.dkr.ecr.us-east-1.amazonaws.com/app:1", identity).
		Return(ImageInfo{Digest: "sha256:abc"}, nil)

	_, err := reader.Read(context.Background(), outputRequest(map[string]any{"image": "123.dkr.ecr.us-east-1.amazonaws.com/app:1"}))
	require.NoError(t, err)
	assert.Equal(t, "123.dkr.ecr.us-east-1.amazonaws.com", gotHost)
}

// A failed sign-in stops the read. It never falls back to ambient credentials.
func TestOutputReader_SignInFailureIsTerminal(t *testing.T) {
	ctrl := gomock.NewController(t)
	inspector := NewMockImageInspector(ctrl) // No Inspect call is expected.
	signInErr := errors.New("sso session expired")
	reader := &outputReader{
		inspector: inspector,
		authenticate: func(context.Context, *output.Request, string) (authn.Authenticator, error) {
			return nil, signInErr
		},
	}

	_, err := reader.Read(context.Background(), outputRequest(map[string]any{"image": "registry/app:1.2"}))
	require.ErrorIs(t, err, signInErr)
	assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
}

// A component with no `auth` section signs in nothing and uses the default keychain.
func TestAuthenticateSourceIdentity_NoAuthSection(t *testing.T) {
	got, err := authenticateSourceIdentity(context.Background(), outputRequest(map[string]any{"image": "registry/app:1.2"}), "registry")
	require.NoError(t, err)
	assert.Nil(t, got)
}

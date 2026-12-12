package workflow

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

var (
	errRegistryCached  = errors.New("no cached credentials")
	errRegistryAuth    = errors.New("login failed")
	errRegistryPrepare = errors.New("prepare failed")
)

func TestRegistryEnvironment(t *testing.T) {
	t.Setenv("ATMOS_REGISTRY_ENV_TEST", "from-process")
	preparedEnv := []string{"DOCKER_CONFIG=/identity/docker", "DUP=1", "DUP=2", "MALFORMED"}

	tests := []struct {
		name     string
		identity string
		nilMgr   bool
		setup    func(m *types.MockAuthManager)
		want     map[string]string
		wantErr  []error
	}{
		{name: "empty identity yields nil", identity: "", want: nil},
		{name: "nil manager yields nil", identity: "dev", nilMgr: true, want: nil},
		{
			name:     "cached credentials are used without authenticating",
			identity: "dev",
			setup: func(m *types.MockAuthManager) {
				m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
				m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).DoAndReturn(
					func(_ context.Context, _ string, current []string) ([]string, error) {
						assert.Contains(t, current, "ATMOS_REGISTRY_ENV_TEST=from-process", "prepared on top of the process env")
						return preparedEnv, nil
					},
				)
			},
			want: map[string]string{"DOCKER_CONFIG": "/identity/docker", "DUP": "2"},
		},
		{
			name:     "missing cached credentials authenticate first",
			identity: "dev",
			setup: func(m *types.MockAuthManager) {
				m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(nil, errRegistryCached)
				m.EXPECT().Authenticate(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
				m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).Return([]string{"A=1"}, nil)
			},
			want: map[string]string{"A": "1"},
		},
		{
			name:     "authentication failure is wrapped",
			identity: "dev",
			setup: func(m *types.MockAuthManager) {
				m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(nil, errRegistryCached)
				m.EXPECT().Authenticate(gomock.Any(), "dev").Return(nil, errRegistryAuth)
			},
			wantErr: []error{errUtils.ErrAuthenticationFailed, errRegistryAuth},
		},
		{
			name:     "user abort surfaces unwrapped",
			identity: "dev",
			setup: func(m *types.MockAuthManager) {
				m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(nil, errRegistryCached)
				m.EXPECT().Authenticate(gomock.Any(), "dev").Return(nil, errUtils.ErrUserAborted)
			},
			wantErr: []error{errUtils.ErrUserAborted},
		},
		{
			name:     "environment preparation failure is wrapped",
			identity: "dev",
			setup: func(m *types.MockAuthManager) {
				m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
				m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).Return(nil, errRegistryPrepare)
			},
			wantErr: []error{errUtils.ErrAuthenticationFailed, errRegistryPrepare},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			var mgr types.AuthManager
			if !tt.nilMgr {
				m := types.NewMockAuthManager(ctrl)
				if tt.setup != nil {
					tt.setup(m)
				}
				mgr = m
			}
			got, err := RegistryEnvironment(context.Background(), mgr, tt.identity, StepEnvLayers{})
			if len(tt.wantErr) > 0 {
				require.Error(t, err)
				for _, want := range tt.wantErr {
					assert.ErrorIs(t, err, want)
				}
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStepRegistryEnvironment(t *testing.T) {
	tests := []struct {
		name       string
		artifacts  *schema.Artifacts
		wantCalled bool
	}{
		{name: "step with images resolves the identity env", artifacts: &schema.Artifacts{Images: []string{"r/app:1"}}, wantCalled: true},
		{name: "step with only artifact paths leaves env nil", artifacts: &schema.Artifacts{Paths: []string{"out"}}},
		{name: "step without artifacts leaves env nil", artifacts: &schema.Artifacts{}},
		{name: "nil artifacts leave env nil", artifacts: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := types.NewMockAuthManager(gomock.NewController(t))
			if tt.wantCalled {
				m.EXPECT().GetCachedCredentials(gomock.Any(), "dev").Return(&types.WhoamiInfo{}, nil)
				m.EXPECT().PrepareShellEnvironment(gomock.Any(), "dev", gomock.Any()).Return([]string{"DOCKER_CONFIG=/x"}, nil)
			}
			got, err := StepRegistryEnvironment(context.Background(), m, tt.artifacts, "dev", StepEnvLayers{})
			require.NoError(t, err)
			if tt.wantCalled {
				assert.Equal(t, map[string]string{"DOCKER_CONFIG": "/x"}, got)
			} else {
				assert.Nil(t, got)
			}
		})
	}
}

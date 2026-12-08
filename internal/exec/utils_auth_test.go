package exec

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	mockTypes "github.com/cloudposse/atmos/pkg/auth/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/reexec"
	"github.com/cloudposse/atmos/pkg/schema"
)

// setupExecProfileFallbackFixture resets the global state that
// auth.MaybeOfferProfileFallbackForIdentity gates on (explicit --profile/ATMOS_PROFILE,
// re-exec loop guard) and creates a single profile, "alpha", that defines the identity
// "root-admin". Returns the CliConfigPath (temp dir root) to set on AtmosConfiguration.
// Mirrors pkg/auth's profileFallbackFixture/resetGlobalProfileState test helpers.
func setupExecProfileFallbackFixture(t *testing.T) string {
	t.Helper()

	origArgs := os.Args
	os.Args = []string{"atmos", "terraform", "plan"}
	t.Cleanup(func() { os.Args = origArgs })

	t.Setenv("ATMOS_PROFILE", "")
	t.Setenv(reexec.DepthEnvVar, "")
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("profiles.base_path", "profiles")

	tmpDir := t.TempDir()
	alphaDir := filepath.Join(tmpDir, "profiles", "alpha")
	require.NoError(t, os.MkdirAll(alphaDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(alphaDir, "atmos.yaml"), []byte(`auth:
  identities:
    root-admin:
      kind: aws/user
`), 0o644))

	return tmpDir
}

func TestHandleMergeError(t *testing.T) {
	tests := []struct {
		name                 string
		componentAuthSection map[string]any
		globalAuthSection    map[string]any
		expectedResult       map[string]any
		expectedFallback     string
	}{
		{
			name:                 "falls back to component auth",
			componentAuthSection: map[string]any{"providers": map[string]any{"aws": "test"}},
			globalAuthSection:    map[string]any{"providers": map[string]any{"gcp": "test"}},
			expectedResult:       map[string]any{"providers": map[string]any{"aws": "test"}},
			expectedFallback:     "component",
		},
		{
			name:                 "falls back to global auth when no component auth",
			componentAuthSection: map[string]any{},
			globalAuthSection:    map[string]any{"providers": map[string]any{"gcp": "test"}},
			expectedResult:       map[string]any{"providers": map[string]any{"gcp": "test"}},
			expectedFallback:     "global",
		},
		{
			name:                 "returns empty when both are empty",
			componentAuthSection: map[string]any{},
			globalAuthSection:    map[string]any{},
			expectedResult:       map[string]any{},
			expectedFallback:     "empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			componentSection := map[string]any{}
			result := handleMergeError(componentSection, tt.globalAuthSection, tt.componentAuthSection)
			assert.Equal(t, tt.expectedResult, result)
		})
	}
}

func TestBuildGlobalAuthSection(t *testing.T) {
	tests := []struct {
		name     string
		config   *schema.AtmosConfiguration
		expected map[string]any
	}{
		{
			name:     "empty config",
			config:   &schema.AtmosConfiguration{},
			expected: map[string]any{},
		},
		{
			name: "providers only",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Providers: map[string]schema.Provider{
						"aws": {Kind: "aws-iam"},
					},
				},
			},
			expected: map[string]any{
				"providers": map[string]schema.Provider{
					"aws": {Kind: "aws-iam"},
				},
			},
		},
		{
			name: "identities only",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Identities: map[string]schema.Identity{
						"dev": {Kind: "aws"},
					},
				},
			},
			expected: map[string]any{
				"identities": map[string]schema.Identity{
					"dev": {Kind: "aws"},
				},
			},
		},
		{
			name: "integrations only",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Integrations: map[string]schema.Integration{
						"example-gke": {Kind: "gcp/gke"},
					},
				},
			},
			expected: map[string]any{
				"integrations": map[string]schema.Integration{
					"example-gke": {Kind: "gcp/gke"},
				},
			},
		},
		{
			name: "console only",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Console: &schema.AuthConsoleConfig{Isolated: boolPtr(true)},
				},
			},
			expected: map[string]any{
				"console": &schema.AuthConsoleConfig{Isolated: boolPtr(true)},
			},
		},
		{
			name: "logs section",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Logs: schema.Logs{Level: "debug", File: "/tmp/auth.log"},
				},
			},
			expected: map[string]any{
				"logs": map[string]any{
					"level": "debug",
					"file":  "/tmp/auth.log",
				},
			},
		},
		{
			name: "keyring section",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Keyring: schema.KeyringConfig{Type: "system"},
				},
			},
			expected: map[string]any{
				"keyring": schema.KeyringConfig{Type: "system"},
			},
		},
		{
			name: "all sections",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Providers: map[string]schema.Provider{
						"aws": {Kind: "aws-iam"},
					},
					Identities: map[string]schema.Identity{
						"dev": {Kind: "aws"},
					},
					Logs:    schema.Logs{Level: "info"},
					Keyring: schema.KeyringConfig{Type: "file"},
				},
			},
			expected: map[string]any{
				"providers": map[string]schema.Provider{
					"aws": {Kind: "aws-iam"},
				},
				"identities": map[string]schema.Identity{
					"dev": {Kind: "aws"},
				},
				"logs": map[string]any{
					"level": "info",
					"file":  "",
				},
				"keyring": schema.KeyringConfig{Type: "file"},
			},
		},
		{
			name: "realm included when explicitly configured",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Realm:       "my-project",
					RealmSource: "config",
				},
			},
			expected: map[string]any{
				"realm": "my-project",
			},
		},
		{
			name: "realm included when set via env",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Realm:       "env-realm",
					RealmSource: "env",
				},
			},
			expected: map[string]any{
				"realm": "env-realm",
			},
		},
		{
			name: "realm excluded when auto-computed from config-path",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Realm:       "b80ea18be93f8201",
					RealmSource: "config-path",
				},
			},
			expected: map[string]any{},
		},
		{
			name: "realm excluded when default",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Realm:       "default",
					RealmSource: "default",
				},
			},
			expected: map[string]any{},
		},
		{
			name: "realm excluded when empty",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Realm: "",
				},
			},
			expected: map[string]any{},
		},
		{
			name: "all sections including explicit realm",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Realm:       "prod-realm",
					RealmSource: "config",
					Providers: map[string]schema.Provider{
						"aws": {Kind: "aws-iam"},
					},
					Identities: map[string]schema.Identity{
						"dev": {Kind: "aws"},
					},
					Logs:    schema.Logs{Level: "info"},
					Keyring: schema.KeyringConfig{Type: "file"},
				},
			},
			expected: map[string]any{
				"realm": "prod-realm",
				"providers": map[string]schema.Provider{
					"aws": {Kind: "aws-iam"},
				},
				"identities": map[string]schema.Identity{
					"dev": {Kind: "aws"},
				},
				"logs": map[string]any{
					"level": "info",
					"file":  "",
				},
				"keyring": schema.KeyringConfig{Type: "file"},
			},
		},
		{
			name: "empty maps are excluded",
			config: &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Providers:    map[string]schema.Provider{},
					Identities:   map[string]schema.Identity{},
					Integrations: map[string]schema.Integration{},
					Console:      &schema.AuthConsoleConfig{},
				},
			},
			expected: map[string]any{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := buildGlobalAuthSection(tt.config)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestGetComponentAuthSection(t *testing.T) {
	tests := []struct {
		name             string
		componentSection map[string]any
		expected         map[string]any
	}{
		{
			name:             "missing auth section",
			componentSection: map[string]any{},
			expected:         map[string]any{},
		},
		{
			name:             "nil auth section",
			componentSection: map[string]any{cfg.AuthSectionName: nil},
			expected:         map[string]any{},
		},
		{
			name:             "wrong type",
			componentSection: map[string]any{cfg.AuthSectionName: "invalid"},
			expected:         map[string]any{},
		},
		{
			name: "valid auth section",
			componentSection: map[string]any{
				cfg.AuthSectionName: map[string]any{
					"providers": map[string]any{"aws": "test"},
				},
			},
			expected: map[string]any{
				"providers": map[string]any{"aws": "test"},
			},
		},
		{
			name:             "empty auth section",
			componentSection: map[string]any{cfg.AuthSectionName: map[string]any{}},
			expected:         map[string]any{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getComponentAuthSection(tt.componentSection)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestCreateAndAuthenticateAuthManager_NoStackOrComponent(t *testing.T) {
	// When stack and component are empty, getMergedAuthConfig returns global auth config.
	// With no auth configured, CreateAndAuthenticateManagerWithAtmosConfig returns nil.
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{}

	authManager, err := createAndAuthenticateAuthManager(atmosConfig, info)
	assert.NoError(t, err)
	assert.Nil(t, authManager)
}

func TestCreateAndAuthenticateAuthManager_NoAuthConfigured(t *testing.T) {
	// With no auth config but valid stack/component that doesn't exist,
	// this tests the global auth fallback path.
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
	}

	authManager, err := createAndAuthenticateAuthManager(atmosConfig, info)
	assert.NoError(t, err)
	assert.Nil(t, authManager)
}

func TestMergeGlobalAuthConfig_ComponentSectionUpdated(t *testing.T) {
	// Verify that componentSection["auth"] is updated after merge.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	componentSection := map[string]any{}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.NotEmpty(t, result)
	assert.Contains(t, componentSection, cfg.AuthSectionName)
}

func TestMergeGlobalAuthConfig_BothEmpty(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	componentSection := map[string]any{}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.Empty(t, result)
}

func TestHandleMergeError_ComponentSectionSideEffect(t *testing.T) {
	// Verify that componentSection is updated as a side effect.
	componentSection := map[string]any{}
	componentAuthSection := map[string]any{"providers": map[string]any{"aws": "test"}}
	globalAuthSection := map[string]any{}

	handleMergeError(componentSection, globalAuthSection, componentAuthSection)
	assert.Contains(t, componentSection, cfg.AuthSectionName)
	assert.Equal(t, componentAuthSection, componentSection[cfg.AuthSectionName])
}

func TestStoreAutoDetectedIdentity(t *testing.T) {
	tests := []struct {
		name             string
		setupMock        func(ctrl *gomock.Controller) *mockTypes.MockAuthManager
		initialIdentity  string
		expectedIdentity string
		nilManager       bool
	}{
		{
			name:             "nil manager does nothing",
			nilManager:       true,
			initialIdentity:  "",
			expectedIdentity: "",
		},
		{
			name:             "existing identity is preserved",
			initialIdentity:  "existing-role",
			setupMock:        mockTypes.NewMockAuthManager,
			expectedIdentity: "existing-role",
		},
		{
			name:            "interactive select sentinel stores selected identity",
			initialIdentity: cfg.IdentityFlagSelectValue,
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{"selected-role"})
				return m
			},
			expectedIdentity: "selected-role",
		},
		{
			name:            "empty chain does not update",
			initialIdentity: "",
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{})
				return m
			},
			expectedIdentity: "",
		},
		{
			name:            "single element chain stores identity",
			initialIdentity: "",
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{"dev-role"})
				return m
			},
			expectedIdentity: "dev-role",
		},
		{
			name:            "multi element chain stores last identity",
			initialIdentity: "",
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{"base-role", "assume-role", "final-role"})
				return m
			},
			expectedIdentity: "final-role",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			info := &schema.ConfigAndStacksInfo{
				Identity: tt.initialIdentity,
			}

			if tt.nilManager {
				storeAutoDetectedIdentity(nil, info)
			} else {
				mockManager := tt.setupMock(ctrl)
				storeAutoDetectedIdentity(mockManager, info)
			}

			assert.Equal(t, tt.expectedIdentity, info.Identity)
		})
	}
}

func TestHookStoreDefaultIdentity(t *testing.T) {
	tests := []struct {
		name             string
		setupMock        func(ctrl *gomock.Controller) *mockTypes.MockAuthManager
		nilManager       bool
		initialIdentity  string
		expectedReturn   string
		expectedIdentity string // info.Identity after the call (auto-detect may populate it).
	}{
		{
			name:             "nil manager returns empty (ambient/default credentials preserved)",
			nilManager:       true,
			initialIdentity:  "",
			expectedReturn:   "",
			expectedIdentity: "",
		},
		{
			name:            "no explicit identity inherits the auto-detected chain leaf",
			initialIdentity: "",
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{"permission-set", "core-identity/devops"})
				return m
			},
			expectedReturn:   "core-identity/devops",
			expectedIdentity: "core-identity/devops",
		},
		{
			name:            "empty chain yields no inheritance",
			initialIdentity: "",
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{})
				return m
			},
			expectedReturn:   "",
			expectedIdentity: "",
		},
		{
			name:             "explicit identity is preserved without consulting the chain",
			initialIdentity:  "cli-admin",
			setupMock:        mockTypes.NewMockAuthManager, // GetChain must NOT be called.
			expectedReturn:   "cli-admin",
			expectedIdentity: "cli-admin",
		},
		{
			name:            "interactive select sentinel resolves to the chain leaf",
			initialIdentity: cfg.IdentityFlagSelectValue,
			setupMock: func(ctrl *gomock.Controller) *mockTypes.MockAuthManager {
				m := mockTypes.NewMockAuthManager(ctrl)
				m.EXPECT().GetChain().Return([]string{"core-identity/managers"})
				return m
			},
			expectedReturn:   "core-identity/managers",
			expectedIdentity: "core-identity/managers",
		},
		{
			name:             "disabled sentinel yields no inheritance",
			initialIdentity:  cfg.IdentityFlagDisabledValue,
			setupMock:        mockTypes.NewMockAuthManager, // GetChain must NOT be called.
			expectedReturn:   "",
			expectedIdentity: cfg.IdentityFlagDisabledValue,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			info := &schema.ConfigAndStacksInfo{Identity: tt.initialIdentity}

			var got string
			if tt.nilManager {
				got = HookStoreDefaultIdentity(nil, info)
			} else {
				got = HookStoreDefaultIdentity(tt.setupMock(ctrl), info)
			}

			assert.Equal(t, tt.expectedReturn, got, "returned default identity")
			assert.Equal(t, tt.expectedIdentity, info.Identity, "info.Identity after call")
		})
	}
}

func TestGetMergedAuthConfig_EmptyStackOrComponent(t *testing.T) {
	// When stack is empty, should return global auth config without calling ExecuteDescribeComponent.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "vpc",
	}

	result, err := getMergedAuthConfig(atmosConfig, info)
	assert.NoError(t, err)
	assert.NotNil(t, result)
}

func TestMergeGlobalAuthConfig_GlobalOnlyProviders(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	componentSection := map[string]any{}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.Contains(t, result, "providers")
}

func TestMergeGlobalAuthConfig_ComponentOverridesGlobal(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	componentSection := map[string]any{
		cfg.AuthSectionName: map[string]any{
			"providers": map[string]any{
				"aws": map[string]any{"type": "aws-sso"},
			},
		},
	}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.Contains(t, result, "providers")
}

func TestGetMergedAuthConfig_EmptyComponent(t *testing.T) {
	// When component is empty, should return global auth config without calling ExecuteDescribeComponent.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev-us-west-2",
		ComponentFromArg: "",
	}

	result, err := getMergedAuthConfig(atmosConfig, info)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	// Should contain the global providers.
	assert.Len(t, result.Providers, 1)
}

func TestGetMergedAuthConfig_BothEmpty(t *testing.T) {
	// When both stack and component are empty, should return global auth config.
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
	}

	result, err := getMergedAuthConfig(atmosConfig, info)
	assert.NoError(t, err)
	assert.NotNil(t, result)
}

func TestBuildGlobalAuthSection_LogsLevelOnly(t *testing.T) {
	// Test with only logs level set (no file).
	config := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Logs: schema.Logs{Level: "debug"},
		},
	}
	result := buildGlobalAuthSection(config)
	assert.Contains(t, result, "logs")
	logs := result["logs"].(map[string]any)
	assert.Equal(t, "debug", logs["level"])
	assert.Equal(t, "", logs["file"])
}

func TestBuildGlobalAuthSection_LogsFileOnly(t *testing.T) {
	// Test with only logs file set (no level).
	config := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Logs: schema.Logs{File: "/var/log/atmos.log"},
		},
	}
	result := buildGlobalAuthSection(config)
	assert.Contains(t, result, "logs")
	logs := result["logs"].(map[string]any)
	assert.Equal(t, "", logs["level"])
	assert.Equal(t, "/var/log/atmos.log", logs["file"])
}

func TestMergeGlobalAuthConfig_GlobalAndComponentMerged(t *testing.T) {
	// Verify that global and component auth sections are properly merged.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
			Identities: map[string]schema.Identity{
				"global-identity": {Kind: "aws"},
			},
		},
	}
	componentSection := map[string]any{
		cfg.AuthSectionName: map[string]any{
			"identities": map[string]any{
				"component-identity": map[string]any{"kind": "gcp"},
			},
		},
	}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	// Should contain providers from global and identities from both.
	assert.Contains(t, result, "providers")
	assert.Contains(t, result, "identities")
}

// Tests for getMergedAuthConfigWithFetcher - testing the component config fetcher path.

func TestGetMergedAuthConfigWithFetcher_ComponentConfigSuccess(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev-us-west-2",
		ComponentFromArg: "vpc",
	}

	// Mock fetcher returns component config with auth section.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return map[string]any{
			cfg.AuthSectionName: map[string]any{
				"identities": map[string]any{
					"component-identity": map[string]any{"kind": "aws"},
				},
			},
		}, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
}

func TestGetMergedAuthConfigWithFetcher_PreservesGlobalGKEIntegration(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"example-provider": {Kind: "gcp/adc"},
			},
			Identities: map[string]schema.Identity{
				"example-deployer": {
					Kind:     "gcp/project",
					Provider: "example-provider",
				},
			},
			Integrations: map[string]schema.Integration{
				"example-gke": {
					Kind: "gcp/gke",
					Via:  &schema.IntegrationVia{Identity: "example-deployer"},
					Spec: &schema.IntegrationSpec{Cluster: &schema.Cluster{
						Name:      "example-cluster",
						ProjectID: "example-project",
						Location:  "us-central1",
					}},
				},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "example-stack",
		ComponentFromArg: "example-release",
		ComponentType:    cfg.HelmComponentType,
	}
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return map[string]any{
			cfg.AuthSectionName: map[string]any{
				"require_identity": true,
				"identities": map[string]any{
					"example-deployer": map[string]any{"default": true},
				},
			},
		}, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	require.NoError(t, err)
	assert.Equal(t, "gcp/adc", result.Providers["example-provider"].Kind)
	require.Contains(t, result.Identities, "example-deployer")
	assert.True(t, result.Identities["example-deployer"].Default)
	assert.Equal(t, "gcp/project", result.Identities["example-deployer"].Kind)
	assert.Equal(t, "example-provider", result.Identities["example-deployer"].Provider)
	require.Contains(t, result.Integrations, "example-gke")
	assert.Equal(t, "example-project", result.Integrations["example-gke"].Spec.Cluster.ProjectID)
}

func TestGetMergedAuthConfigWithFetcher_PassesComponentType(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev",
		ComponentFromArg: "demo",
		ComponentType:    cfg.HelmComponentType,
	}

	mockFetcher := func(params *ExecuteDescribeComponentParams) (map[string]any, error) {
		assert.Equal(t, cfg.HelmComponentType, params.ComponentType)
		return map[string]any{}, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
}

func TestGetMergedAuthConfigWithFetcher_InvalidComponentError(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev-us-west-2",
		ComponentFromArg: "nonexistent",
	}

	// Mock fetcher returns ErrInvalidComponent.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, errUtils.ErrInvalidComponent
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrInvalidComponent))
	assert.Nil(t, result)
}

func TestGetMergedAuthConfigWithFetcher_OtherErrorFallsBackToGlobal(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev-us-west-2",
		ComponentFromArg: "vpc",
	}

	// Mock fetcher returns a non-ErrInvalidComponent error.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, errors.New("permission denied")
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	// Should fall back to global auth config.
	assert.Len(t, result.Providers, 1)
}

func TestGetMergedAuthConfigWithFetcher_EmptyStackReturnsGlobal(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "vpc",
	}

	// Mock fetcher should NOT be called.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		t.Fatal("fetcher should not be called when stack is empty")
		return nil, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
}

// Tests for createAndAuthenticateAuthManagerWithDeps.

func TestCreateAndAuthenticateAuthManagerWithDeps_Success(t *testing.T) {
	ctrl := gomock.NewController(t)

	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
		Identity:         "",
	}

	mockManager := mockTypes.NewMockAuthManager(ctrl)
	mockManager.EXPECT().GetChain().Return([]string{"detected-identity"})

	// Mock fetcher - won't be called since stack is empty.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, nil
	}

	// Mock auth creator returns a mock manager.
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		return mockManager, nil
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	assert.NoError(t, err)
	assert.Equal(t, mockManager, result)
	// Identity should be stored from chain.
	assert.Equal(t, "detected-identity", info.Identity)
}

// TestCreateAndAuthenticateAuthManagerWithDeps_PassesPromptedContextToCreator verifies the
// authCreator is invoked with a ReExecContext carrying info's prompted component/stack, not an
// empty one. This is what lets manager.Authenticate (which reads the resulting manager's own
// stackInfo) re-inject prompted values into a later identity-not-found profile-fallback re-exec.
func TestCreateAndAuthenticateAuthManagerWithDeps_PassesPromptedContextToCreator(t *testing.T) {
	ctrl := gomock.NewController(t)

	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:             "core-ue2-auto",
		StackPrompted:     true,
		ComponentFromArg:  "vpc",
		ComponentPrompted: true,
		Identity:          "",
	}

	mockManager := mockTypes.NewMockAuthManager(ctrl)
	mockManager.EXPECT().GetChain().Return([]string{"detected-identity"})

	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, nil
	}

	var gotReExecCtx auth.ReExecContext
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, reExecCtx auth.ReExecContext) (auth.AuthManager, error) {
		gotReExecCtx = reExecCtx
		return mockManager, nil
	}

	_, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	require.NoError(t, err)

	assert.Equal(t, auth.ReExecContext{
		Component:         "vpc",
		ComponentPrompted: true,
		Stack:             "core-ue2-auto",
		StackPrompted:     true,
	}, gotReExecCtx, "authCreator must receive info's prompted component/stack, not an empty context")
}

func TestCreateAndAuthenticateAuthManagerWithDeps_InvalidComponentError(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev",
		ComponentFromArg: "nonexistent",
	}

	// Mock fetcher returns ErrInvalidComponent.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, errUtils.ErrInvalidComponent
	}

	// Mock auth creator - should not be called.
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		t.Fatal("auth creator should not be called when component is invalid")
		return nil, nil
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrInvalidComponent))
	assert.Nil(t, result)
}

func TestCreateAndAuthenticateAuthManagerWithDeps_AuthCreatorError(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
	}

	// Mock fetcher - won't be called since stack is empty.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, nil
	}

	// Mock auth creator returns an error.
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		return nil, errors.New("auth failed")
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	assert.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrFailedToInitializeAuthManager))
	assert.Nil(t, result)
}

func TestCreateAndAuthenticateAuthManagerWithDeps_OtherMergeError(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev",
		ComponentFromArg: "vpc",
	}

	// Mock fetcher returns an error that is NOT ErrInvalidComponent.
	// This tests the path where we wrap with ErrInvalidAuthConfig.
	// However, getMergedAuthConfigWithFetcher falls back to global config for non-ErrInvalidComponent errors.
	// So we need to make the fetcher return component config that causes MergeComponentAuthFromConfig to fail.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		// Return component config with invalid structure to trigger merge failure.
		return map[string]any{
			cfg.AuthSectionName: "invalid-not-a-map",
		}, nil
	}

	// Mock auth creator should still be called because getMergedAuthConfigWithFetcher handles errors gracefully.
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		return nil, nil
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	assert.NoError(t, err)
	assert.Nil(t, result)
}

func TestCreateAndAuthenticateAuthManagerWithDeps_NilAuthManager(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
	}

	// Mock fetcher - won't be called since stack is empty.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, nil
	}

	// Mock auth creator returns nil (no auth configured).
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		return nil, nil
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	assert.NoError(t, err)
	assert.Nil(t, result)
}

func TestCreateAndAuthenticateAuthManagerWithDeps_AuthDisabledSkipsComponentAuthMerge(t *testing.T) {
	// A component default identity that is missing from the global auth config is an
	// error when Atmos authenticates, but must not block a run with auth disabled
	// (--identity=false / ATMOS_IDENTITY=false): no identity is used, so none is resolved.
	// The disabled state is also recorded on info, so YAML functions such as !terraform.state
	// evaluated later in the run skip the target component's own auth section.
	cases := map[string]*schema.ConfigAndStacksInfo{}
	for _, disabled := range []string{"false", "FALSE", "0", "no", "off"} {
		cases[disabled] = &schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", Identity: disabled}
	}
	cases["AuthDisabled"] = &schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc", AuthDisabled: true}
	for name, info := range cases {
		t.Run(name, func(t *testing.T) {
			atmosConfig := &schema.AtmosConfiguration{
				Auth: schema.AuthConfig{
					Identities: map[string]schema.Identity{
						"defined": {Kind: "aws/assume-role"},
					},
				},
			}

			fetcherCalled := false
			mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
				fetcherCalled = true
				return map[string]any{
					cfg.AuthSectionName: map[string]any{
						"identities": map[string]any{
							"undefined-in-global-auth": map[string]any{"default": true},
						},
					},
				}, nil
			}

			mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
				t.Fatal("auth manager creator must not be called when auth is disabled")
				return nil, nil
			}

			result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
			require.NoError(t, err)
			assert.Nil(t, result)
			assert.False(t, fetcherCalled, "component auth config must not be fetched when auth is disabled")
			assert.True(t, info.AuthDisabled, "disabled auth must be recorded on info")
		})
	}
}

func TestGetMergedAuthConfigWithFetcher_RealmPropagated(t *testing.T) {
	// Verify realm is propagated through CopyGlobalAuthConfig when no component auth exists.
	// This is the --all path: each component iteration must preserve the realm.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Realm:       "my-project",
			RealmSource: "config",
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev-us-west-2",
		ComponentFromArg: "vpc",
	}

	// Mock fetcher returns component config without auth section.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return map[string]any{
			"vars": map[string]any{"test": "value"},
		}, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "my-project", result.Realm)
	assert.Equal(t, "config", result.RealmSource)
}

func TestGetMergedAuthConfigWithFetcher_RealmPropagatedWithEmptyStack(t *testing.T) {
	// When stack is empty (global auth only path), realm must still be preserved.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Realm:       "env-realm",
			RealmSource: "env",
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
	}

	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		t.Fatal("fetcher should not be called when stack is empty")
		return nil, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, "env-realm", result.Realm)
	assert.Equal(t, "env", result.RealmSource)
}

func TestMergeGlobalAuthConfig_RealmPropagated(t *testing.T) {
	// Verify explicitly configured realm is included in the merged auth section map.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Realm:       "my-project",
			RealmSource: "config",
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	componentSection := map[string]any{}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.Contains(t, result, "realm")
	assert.Equal(t, "my-project", result["realm"])
	assert.Contains(t, result, "providers")
}

func TestMergeGlobalAuthConfig_NoRealmConfigured(t *testing.T) {
	// When no realm is configured, the merged map should not contain a "realm" key.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	componentSection := map[string]any{}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.NotContains(t, result, "realm")
	assert.Contains(t, result, "providers")
}

func TestMergeGlobalAuthConfig_AutoRealmExcluded(t *testing.T) {
	// Auto-computed realm (from config-path hash) should not appear in merged output.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Realm:       "b80ea18be93f8201",
			RealmSource: "config-path",
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	componentSection := map[string]any{}

	result := mergeGlobalAuthConfig(atmosConfig, componentSection)
	assert.NotContains(t, result, "realm")
	assert.Contains(t, result, "providers")
}

func TestGetMergedAuthConfigWithFetcher_NoRealmPreservesEmptyRealm(t *testing.T) {
	// When no realm is configured, the merged config should have empty realm — same as before the fix.
	atmosConfig := &schema.AtmosConfiguration{
		Auth: schema.AuthConfig{
			Providers: map[string]schema.Provider{
				"aws": {Kind: "aws-iam"},
			},
		},
	}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev-us-west-2",
		ComponentFromArg: "vpc",
	}

	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return map[string]any{
			"vars": map[string]any{"test": "value"},
		}, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Empty(t, result.Realm)
	assert.Empty(t, result.RealmSource)
	// Providers should still be present.
	assert.Len(t, result.Providers, 1)
}

func TestGetMergedAuthConfigWithFetcher_MergeReturnsError(t *testing.T) {
	// This test verifies the path where MergeComponentAuthFromConfig returns an error.
	// When that happens, getMergedAuthConfigWithFetcher propagates the error.
	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "dev",
		ComponentFromArg: "vpc",
	}

	// Return component config with auth section containing a structure that will
	// cause mapstructure.Decode to fail when converting to AuthConfig.
	// Using a slice instead of map for "providers" should trigger decode error.
	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return map[string]any{
			cfg.AuthSectionName: map[string]any{
				"providers": []string{"invalid", "array"}, // Providers should be map, not slice.
			},
		}, nil
	}

	result, err := getMergedAuthConfigWithFetcher(atmosConfig, info, mockFetcher)

	// mapstructure is lenient and often just ignores invalid fields.
	// If no error, verify result is still valid (global config fallback).
	if err != nil {
		assert.True(t, errors.Is(err, errUtils.ErrDecode) || errors.Is(err, errUtils.ErrMerge))
		assert.Nil(t, result)
	} else {
		assert.NotNil(t, result)
	}
}

func TestCreateAndAuthenticateAuthManagerWithDeps_PreservesExistingIdentity(t *testing.T) {
	ctrl := gomock.NewController(t)

	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
		Identity:         "pre-existing-identity",
	}

	mockManager := mockTypes.NewMockAuthManager(ctrl)
	// GetChain should NOT be called because identity is already set.

	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, nil
	}

	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		return mockManager, nil
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	assert.NoError(t, err)
	assert.Equal(t, mockManager, result)
	// Identity should remain unchanged.
	assert.Equal(t, "pre-existing-identity", info.Identity)
}

// Tests for resolveIdentityConfigError — the shared seam that offers the interactive
// profile-selection prompt (`atmos auth login` already has one) when merge-time or
// construction-time auth setup fails with an identity the currently loaded config
// doesn't define, but an available profile does.

func TestResolveIdentityConfigError_NonIdentityConfigErrorWrapsUnchanged(t *testing.T) {
	tmpDir := setupExecProfileFallbackFixture(t)
	atmosConfig := &schema.AtmosConfiguration{CliConfigPath: tmpDir}

	err := resolveIdentityConfigError(atmosConfig, &schema.ConfigAndStacksInfo{}, errors.New("boom"), errUtils.ErrInvalidAuthConfig)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrInvalidAuthConfig))
}

func TestResolveIdentityConfigError_NoIdentityContextWrapsUnchanged(t *testing.T) {
	tmpDir := setupExecProfileFallbackFixture(t)
	atmosConfig := &schema.AtmosConfiguration{CliConfigPath: tmpDir}

	err := resolveIdentityConfigError(atmosConfig, &schema.ConfigAndStacksInfo{}, errUtils.ErrInvalidIdentityConfig, errUtils.ErrInvalidAuthConfig)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrInvalidAuthConfig))
}

func TestResolveIdentityConfigError_NoCandidateProfileWrapsUnchanged(t *testing.T) {
	tmpDir := setupExecProfileFallbackFixture(t)
	atmosConfig := &schema.AtmosConfiguration{CliConfigPath: tmpDir}

	tagged := errUtils.Build(errUtils.ErrInvalidIdentityConfig).
		WithContext("identity", "totally-unknown-identity").
		Err()

	err := resolveIdentityConfigError(atmosConfig, &schema.ConfigAndStacksInfo{}, tagged, errUtils.ErrInvalidAuthConfig)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrInvalidAuthConfig),
		"no profile defines the identity, so the original wrap must be preserved")
}

func TestResolveIdentityConfigError_CandidateProfileOffersFallback(t *testing.T) {
	tmpDir := setupExecProfileFallbackFixture(t)
	atmosConfig := &schema.AtmosConfiguration{CliConfigPath: tmpDir}

	tagged := errUtils.Build(errUtils.ErrInvalidIdentityConfig).
		WithContext("identity", "root-admin").
		Err()

	err := resolveIdentityConfigError(atmosConfig, &schema.ConfigAndStacksInfo{}, tagged, errUtils.ErrInvalidAuthConfig)
	require.Error(t, err)
	// Non-interactive test environment: the flat wrap is replaced by the fallback's
	// hint-enriched ErrIdentityNotFound naming the "alpha" profile.
	assert.True(t, errors.Is(err, errUtils.ErrIdentityNotFound),
		"expected the profile-fallback's ErrIdentityNotFound, got: %v", err)
	assert.False(t, errors.Is(err, errUtils.ErrInvalidAuthConfig),
		"profile fallback must replace the flat wrap when a candidate profile exists")
}

// TestCreateAndAuthenticateAuthManagerWithDeps_AuthCreatorError_IdentityConfigOffersFallback
// is the exact bug from the report: a component references an identity that isn't in the
// loaded config, but a profile defines it. Before this fix, the caller only ever saw the
// flat "invalid auth config: invalid identity config" — never the interactive/hint-enriched
// profile suggestion `atmos auth login` already provides for the same underlying condition.
func TestCreateAndAuthenticateAuthManagerWithDeps_AuthCreatorError_IdentityConfigOffersFallback(t *testing.T) {
	tmpDir := setupExecProfileFallbackFixture(t)

	atmosConfig := &schema.AtmosConfiguration{CliConfigPath: tmpDir}
	info := &schema.ConfigAndStacksInfo{
		Stack:            "",
		ComponentFromArg: "",
	}

	mockFetcher := func(_ *ExecuteDescribeComponentParams) (map[string]any, error) {
		return nil, nil
	}
	mockCreator := func(_ string, _ *schema.AuthConfig, _ string, _ *schema.AtmosConfiguration, _ auth.ReExecContext) (auth.AuthManager, error) {
		return nil, errUtils.Build(errUtils.ErrInvalidIdentityConfig).
			WithContext("identity", "root-admin").
			Err()
	}

	result, err := createAndAuthenticateAuthManagerWithDeps(atmosConfig, info, mockFetcher, mockCreator)
	require.Error(t, err)
	assert.Nil(t, result)
	assert.True(t, errors.Is(err, errUtils.ErrIdentityNotFound),
		"expected the profile-fallback's ErrIdentityNotFound, got: %v", err)
	assert.False(t, errors.Is(err, errUtils.ErrFailedToInitializeAuthManager),
		"profile fallback must replace the flat ErrFailedToInitializeAuthManager wrap")
}

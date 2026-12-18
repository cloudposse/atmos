package config

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func Test_setFeatureFlags(t *testing.T) {
	// Test cases
	tests := []struct {
		name            string
		configAndStacks schema.ConfigAndStacksInfo
		expectedConfig  schema.AtmosConfiguration
		expectError     bool
		errorMessage    string
	}{
		{
			name: "test all feature flags",
			configAndStacks: schema.ConfigAndStacksInfo{
				DeployRunInit:           "true",
				AutoGenerateBackendFile: "true",
				WorkflowsDir:            "/custom/workflows",
				InitRunReconfigure:      "true",
				InitPassVars:            "true",
				PlanSkipPlanfile:        "true",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						DeployRunInit:           true,
						AutoGenerateBackendFile: true,
						InitRunReconfigure:      true,
						Init: schema.TerraformInit{
							PassVars: true,
							// The legacy --init-run-reconfigure flag also sets the effective policy.
							Reconfigure: schema.TerraformInitReconfigureAuto,
						},
						Plan: schema.TerraformPlan{
							SkipPlanfile: true,
						},
					},
				},
				Workflows: schema.Workflows{
					BasePath: "/custom/workflows",
				},
			},
			expectError: false,
		},
		{
			name: "test partial feature flags",
			configAndStacks: schema.ConfigAndStacksInfo{
				DeployRunInit:      "false",
				InitRunReconfigure: "true",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						DeployRunInit:      false,
						InitRunReconfigure: true,
						// Default values for other fields
						AutoGenerateBackendFile: false,
						Init: schema.TerraformInit{
							PassVars: false,
							// The legacy --init-run-reconfigure flag also sets the effective policy.
							Reconfigure: schema.TerraformInitReconfigureAuto,
						},
						Plan: schema.TerraformPlan{
							SkipPlanfile: false,
						},
					},
				},
				Workflows: schema.Workflows{
					BasePath: "",
				},
			},
			expectError: false,
		},
		{
			name: "test invalid boolean",
			configAndStacks: schema.ConfigAndStacksInfo{
				DeployRunInit: "not-a-boolean",
			},
			expectError:  true,
			errorMessage: "strconv.ParseBool: parsing \"not-a-boolean\": invalid syntax",
		},
		{
			name: "test init mode/reconfigure/upgrade flags",
			configAndStacks: schema.ConfigAndStacksInfo{
				InitMode:        "never",
				InitReconfigure: "always",
				InitUpgrade:     "always",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						Init: schema.TerraformInit{
							Mode:        schema.TerraformInitModeNever,
							Reconfigure: schema.TerraformInitReconfigureAlways,
							Upgrade:     schema.TerraformInitUpgradeAlways,
						},
					},
				},
			},
			expectError: false,
		},
		{
			name: "test invalid init.mode flag",
			configAndStacks: schema.ConfigAndStacksInfo{
				InitMode: "sometimes",
			},
			expectError:  true,
			errorMessage: errUtils.ErrInvalidInitMode.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a default config
			config := &schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						// Initialize with default values
						DeployRunInit:           false,
						AutoGenerateBackendFile: false,
						InitRunReconfigure:      false,
						Init: schema.TerraformInit{
							PassVars: false,
						},
						Plan: schema.TerraformPlan{
							SkipPlanfile: false,
						},
					},
				},
				Workflows: schema.Workflows{
					BasePath: "",
				},
			}

			err := setFeatureFlags(config, &tt.configAndStacks)

			if tt.expectError {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errorMessage)
			} else {
				assert.NoError(t, err)
				// Compare relevant fields
				assert.Equal(t, tt.expectedConfig.Components.Terraform.DeployRunInit, config.Components.Terraform.DeployRunInit)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.AutoGenerateBackendFile, config.Components.Terraform.AutoGenerateBackendFile)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.InitRunReconfigure, config.Components.Terraform.InitRunReconfigure)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.Init.PassVars, config.Components.Terraform.Init.PassVars)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.Init.Mode, config.Components.Terraform.Init.Mode)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.Init.Reconfigure, config.Components.Terraform.Init.Reconfigure)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.Init.Upgrade, config.Components.Terraform.Init.Upgrade)
				assert.Equal(t, tt.expectedConfig.Components.Terraform.Plan.SkipPlanfile, config.Components.Terraform.Plan.SkipPlanfile)
				assert.Equal(t, tt.expectedConfig.Workflows.BasePath, config.Workflows.BasePath)
			}
		})
	}
}

func Test_processEnvVars(t *testing.T) {
	// Test cases
	tests := []struct {
		name           string
		envVars        map[string]string
		expectedConfig schema.AtmosConfiguration
		expectError    bool
		errorMessage   string
	}{
		{
			name: "test string env vars",
			envVars: map[string]string{
				"ATMOS_BASE_PATH":        "/test/base/path",
				"ATMOS_VENDOR_BASE_PATH": "/test/vendor/path",
				"ATMOS_STACKS_BASE_PATH": "/test/stacks/path",
			},
			expectedConfig: schema.AtmosConfiguration{
				BasePath: "/test/base/path",
				Vendor:   schema.Vendor{BasePath: "/test/vendor/path"},
				Stacks:   schema.Stacks{BasePath: "/test/stacks/path"},
			},
			expectError: false,
		},
		{
			name: "test list env vars",
			envVars: map[string]string{
				"ATMOS_STACKS_INCLUDED_PATHS": "path1,path2,path3",
				"ATMOS_STACKS_EXCLUDED_PATHS": "path4,path5",
			},
			expectedConfig: schema.AtmosConfiguration{
				Stacks: schema.Stacks{
					IncludedPaths: []string{"path1", "path2", "path3"},
					ExcludedPaths: []string{"path4", "path5"},
				},
			},
			expectError: false,
		},
		{
			name: "test stack name and template env vars",
			envVars: map[string]string{
				"ATMOS_STACKS_NAME_PATTERN":  "pattern-{tenant}-{environment}-{stage}",
				"ATMOS_STACKS_NAME_TEMPLATE": "template-{tenant}-{environment}-{stage}",
			},
			expectedConfig: schema.AtmosConfiguration{
				Stacks: schema.Stacks{
					NamePattern:  "pattern-{tenant}-{environment}-{stage}",
					NameTemplate: "template-{tenant}-{environment}-{stage}",
				},
			},
			expectError: false,
		},
		{
			name: "test terraform config env vars",
			envVars: map[string]string{
				"ATMOS_COMPONENTS_TERRAFORM_COMMAND":                    "/path/to/terraform",
				"ATMOS_COMPONENTS_TERRAFORM_BASE_PATH":                  "/terraform/base/path",
				"ATMOS_COMPONENTS_TERRAFORM_APPEND_USER_AGENT":          "true",
				"ATMOS_COMPONENTS_TERRAFORM_AUTO_GENERATE_BACKEND_FILE": "true",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						Command:                 "/path/to/terraform",
						BasePath:                "/terraform/base/path",
						AppendUserAgent:         "true",
						AutoGenerateBackendFile: true,
					},
				},
			},
			expectError: false,
		},
		{
			name: "test helmfile config env vars",
			envVars: map[string]string{
				"ATMOS_COMPONENTS_HELMFILE_COMMAND":                  "/path/to/helmfile",
				"ATMOS_COMPONENTS_HELMFILE_BASE_PATH":                "/helmfile/base/path",
				"ATMOS_COMPONENTS_HELMFILE_USE_EKS":                  "true",
				"ATMOS_COMPONENTS_HELMFILE_KUBECONFIG_PATH":          "/path/to/kubeconfig",
				"ATMOS_COMPONENTS_HELMFILE_HELM_AWS_PROFILE_PATTERN": "{namespace}-{tenant}-{environment}-{stage}-helm-aws-profile",
				"ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME_PATTERN":     "{namespace}-{tenant}-{environment}-{stage}-cluster",
				"ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME":             "prod-cluster",
				"ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME_TEMPLATE":    "{{ .vars.namespace }}-{{ .vars.stage }}-eks",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Helmfile: schema.Helmfile{
						Command:               "/path/to/helmfile",
						BasePath:              "/helmfile/base/path",
						UseEKS:                true,
						KubeconfigPath:        "/path/to/kubeconfig",
						HelmAwsProfilePattern: "{namespace}-{tenant}-{environment}-{stage}-helm-aws-profile",
						ClusterNamePattern:    "{namespace}-{tenant}-{environment}-{stage}-cluster",
						ClusterName:           "prod-cluster",
						ClusterNameTemplate:   "{{ .vars.namespace }}-{{ .vars.stage }}-eks",
					},
				},
			},
			expectError: false,
		},
		{
			name: "test packer config env vars",
			envVars: map[string]string{
				"ATMOS_COMPONENTS_PACKER_COMMAND":   "/path/to/packer",
				"ATMOS_COMPONENTS_PACKER_BASE_PATH": "/packer/base/path",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Packer: schema.Packer{
						Command:  "/path/to/packer",
						BasePath: "/packer/base/path",
					},
				},
			},
			expectError: false,
		},
		{
			name: "test workflows config env var",
			envVars: map[string]string{
				"ATMOS_WORKFLOWS_BASE_PATH": "/workflows/base/path",
			},
			expectedConfig: schema.AtmosConfiguration{
				Workflows: schema.Workflows{
					BasePath: "/workflows/base/path",
				},
			},
			expectError: false,
		},
		{
			name: "test schema config env vars",
			envVars: map[string]string{
				"ATMOS_SCHEMAS_JSONSCHEMA_BASE_PATH": "/schemas/jsonschema",
				"ATMOS_SCHEMAS_OPA_BASE_PATH":        "/schemas/opa",
				"ATMOS_SCHEMAS_CUE_BASE_PATH":        "/schemas/cue",
				"ATMOS_SCHEMAS_ATMOS_MANIFEST":       "/schemas/atmos-manifest.json",
			},
			expectedConfig: schema.AtmosConfiguration{
				Schemas: map[string]interface{}{
					"jsonschema": schema.ResourcePath{BasePath: "/schemas/jsonschema"},
					"opa":        schema.ResourcePath{BasePath: "/schemas/opa"},
					"cue":        schema.ResourcePath{BasePath: "/schemas/cue"},
					"atmos":      schema.SchemaRegistry{Manifest: "/schemas/atmos-manifest.json"},
				},
			},
			expectError: false,
		},
		{
			name: "test boolean env vars",
			envVars: map[string]string{
				"ATMOS_COMPONENTS_TERRAFORM_APPLY_AUTO_APPROVE":   "true",
				"ATMOS_COMPONENTS_TERRAFORM_DEPLOY_RUN_INIT":      "false",
				"ATMOS_COMPONENTS_TERRAFORM_INIT_RUN_RECONFIGURE": "true",
				"ATMOS_COMPONENTS_TERRAFORM_INIT_PASS_VARS":       "true",
				"ATMOS_COMPONENTS_TERRAFORM_PLAN_SKIP_PLANFILE":   "true",
			},
			expectedConfig: schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						ApplyAutoApprove:   true,
						DeployRunInit:      false,
						InitRunReconfigure: true,
						Init: schema.TerraformInit{
							PassVars: true,
						},
						Plan: schema.TerraformPlan{
							SkipPlanfile: true,
						},
					},
				},
			},
			expectError: false,
		},
		{
			name: "test invalid boolean env var",
			envVars: map[string]string{
				"ATMOS_COMPONENTS_TERRAFORM_APPLY_AUTO_APPROVE": "not-a-boolean",
			},
			expectError:  true,
			errorMessage: "strconv.ParseBool: parsing \"not-a-boolean\": invalid syntax",
		},
		{
			name: "ATMOS_CI_COMMENTS_ENABLED=true enables CI comments",
			envVars: map[string]string{
				"ATMOS_CI_COMMENTS_ENABLED": "true",
			},
			expectedConfig: schema.AtmosConfiguration{
				CI: schema.CIConfig{
					Comments: schema.CICommentsConfig{Enabled: ciBoolPtr(true)},
				},
			},
			expectError: false,
		},
		{
			name: "ATMOS_CI_COMMENTS_ENABLED=false disables CI comments",
			envVars: map[string]string{
				"ATMOS_CI_COMMENTS_ENABLED": "false",
			},
			expectedConfig: schema.AtmosConfiguration{
				CI: schema.CIConfig{
					Comments: schema.CICommentsConfig{Enabled: ciBoolPtr(false)},
				},
			},
			expectError: false,
		},
		{
			name: "ATMOS_CI_COMMENTS_ENABLED invalid value logs warning without error",
			envVars: map[string]string{
				"ATMOS_CI_COMMENTS_ENABLED": "not-a-bool",
			},
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set up environment variables for the test case
			for k, v := range tt.envVars {
				t.Setenv(k, v)
			}

			// Clean up environment variables after the test
			defer func() {
				for k := range tt.envVars {
					os.Unsetenv(k)
				}
			}()

			// Create a default config and apply env vars
			config := &schema.AtmosConfiguration{
				Schemas: make(map[string]interface{}),
			}

			err := processEnvVars(config)

			if tt.expectError {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errorMessage)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// ciBoolPtr is a test helper for constructing *bool literals.
func ciBoolPtr(b bool) *bool { return &b }

func TestProcessEnvVars_CICommentsEnabled(t *testing.T) {
	tests := []struct {
		name    string
		envVal  string
		initial *bool
		want    *bool
	}{
		{
			name:    "env var true overrides false yaml default",
			envVal:  "true",
			initial: ciBoolPtr(false),
			want:    ciBoolPtr(true),
		},
		{
			name:    "env var false overrides true yaml setting",
			envVal:  "false",
			initial: ciBoolPtr(true),
			want:    ciBoolPtr(false),
		},
		{
			name:    "env var 1 enables CI comments",
			envVal:  "1",
			initial: ciBoolPtr(false),
			want:    ciBoolPtr(true),
		},
		{
			name:    "env var 0 disables CI comments",
			envVal:  "0",
			initial: ciBoolPtr(true),
			want:    ciBoolPtr(false),
		},
		{
			name:    "env var true overrides unset (nil) yaml default",
			envVal:  "true",
			initial: nil,
			want:    ciBoolPtr(true),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ATMOS_CI_COMMENTS_ENABLED", tt.envVal)

			config := &schema.AtmosConfiguration{
				Schemas: make(map[string]interface{}),
				CI: schema.CIConfig{
					Comments: schema.CICommentsConfig{Enabled: tt.initial},
				},
			}

			err := processEnvVars(config)
			assert.NoError(t, err)
			require.NotNil(t, config.CI.Comments.Enabled)
			assert.Equal(t, *tt.want, *config.CI.Comments.Enabled)
		})
	}

	t.Run("env var not set leaves yaml value unchanged", func(t *testing.T) {
		// Empty string is treated as unset — env var is not processed.
		t.Setenv("ATMOS_CI_COMMENTS_ENABLED", "")

		config := &schema.AtmosConfiguration{
			Schemas: make(map[string]interface{}),
			CI: schema.CIConfig{
				Comments: schema.CICommentsConfig{Enabled: ciBoolPtr(true)},
			},
		}

		err := processEnvVars(config)
		assert.NoError(t, err)
		require.NotNil(t, config.CI.Comments.Enabled)
		assert.True(t, *config.CI.Comments.Enabled)
	})

	t.Run("env var not set leaves nil (unset) value unchanged", func(t *testing.T) {
		t.Setenv("ATMOS_CI_COMMENTS_ENABLED", "")

		config := &schema.AtmosConfiguration{
			Schemas: make(map[string]interface{}),
		}

		err := processEnvVars(config)
		assert.NoError(t, err)
		assert.Nil(t, config.CI.Comments.Enabled, "nil should remain nil when env var is unset")
	})

	t.Run("invalid env var value logs warning and leaves value unchanged (true)", func(t *testing.T) {
		t.Setenv("ATMOS_CI_COMMENTS_ENABLED", "not-a-bool")

		config := &schema.AtmosConfiguration{
			Schemas: make(map[string]interface{}),
			CI: schema.CIConfig{
				Comments: schema.CICommentsConfig{Enabled: ciBoolPtr(true)},
			},
		}

		err := processEnvVars(config)
		assert.NoError(t, err)
		require.NotNil(t, config.CI.Comments.Enabled)
		assert.True(t, *config.CI.Comments.Enabled)
	})

	t.Run("invalid env var value logs warning and leaves value unchanged (false)", func(t *testing.T) {
		t.Setenv("ATMOS_CI_COMMENTS_ENABLED", "not-a-bool")

		config := &schema.AtmosConfiguration{
			Schemas: make(map[string]interface{}),
			CI: schema.CIConfig{
				Comments: schema.CICommentsConfig{Enabled: ciBoolPtr(false)},
			},
		}

		err := processEnvVars(config)
		assert.NoError(t, err)
		require.NotNil(t, config.CI.Comments.Enabled)
		assert.False(t, *config.CI.Comments.Enabled)
	})
}

// TestProcessEnvVars_TerraformFlags covers the 5 ATMOS_COMPONENTS_TERRAFORM_FLAGS_*
// env vars, including pointer-vs-nil semantics for Lock/Parallelism/Refresh (an unset
// env var must leave the field nil, not default it to false/0).
func TestProcessEnvVars_TerraformFlags(t *testing.T) {
	t.Run("all five env vars set", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_LOCK_TIMEOUT", "5m")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_LOCK", "false")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_PARALLELISM", "4")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_REFRESH", "false")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_COMPACT_WARNINGS", "true")

		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.NoError(t, err)

		assert.Equal(t, "5m", config.Components.Terraform.Flags.LockTimeout)
		require.NotNil(t, config.Components.Terraform.Flags.Lock)
		assert.False(t, *config.Components.Terraform.Flags.Lock)
		require.NotNil(t, config.Components.Terraform.Flags.Parallelism)
		assert.Equal(t, 4, *config.Components.Terraform.Flags.Parallelism)
		require.NotNil(t, config.Components.Terraform.Flags.Refresh)
		assert.False(t, *config.Components.Terraform.Flags.Refresh)
		assert.True(t, config.Components.Terraform.Flags.CompactWarnings)
	})

	t.Run("unset env vars leave pointer fields nil, not false/zero", func(t *testing.T) {
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.NoError(t, err)

		assert.Empty(t, config.Components.Terraform.Flags.LockTimeout)
		assert.Nil(t, config.Components.Terraform.Flags.Lock)
		assert.Nil(t, config.Components.Terraform.Flags.Parallelism)
		assert.Nil(t, config.Components.Terraform.Flags.Refresh)
		assert.False(t, config.Components.Terraform.Flags.CompactWarnings)
	})

	t.Run("invalid parallelism value errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_PARALLELISM", "not-a-number")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
	})

	t.Run("invalid lock value errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_LOCK", "not-a-boolean")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
	})

	t.Run("invalid refresh value errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_REFRESH", "not-a-boolean")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
	})

	t.Run("invalid compact_warnings value errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_COMPACT_WARNINGS", "not-a-boolean")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
	})

	t.Run("env vars override preconfigured values", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_LOCK_TIMEOUT", "10m")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_LOCK", "true")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_PARALLELISM", "8")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_REFRESH", "true")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_FLAGS_COMPACT_WARNINGS", "false")

		preconfiguredParallelism := 2
		preconfiguredLock := false
		preconfiguredRefresh := false
		config := &schema.AtmosConfiguration{
			Schemas: make(map[string]interface{}),
			Components: schema.Components{
				Terraform: schema.Terraform{
					Flags: schema.TerraformFlags{
						LockTimeout:     "1m",
						Lock:            &preconfiguredLock,
						Parallelism:     &preconfiguredParallelism,
						Refresh:         &preconfiguredRefresh,
						CompactWarnings: true,
					},
				},
			},
		}

		err := processEnvVars(config)
		require.NoError(t, err)

		assert.Equal(t, "10m", config.Components.Terraform.Flags.LockTimeout)
		require.NotNil(t, config.Components.Terraform.Flags.Lock)
		assert.True(t, *config.Components.Terraform.Flags.Lock)
		require.NotNil(t, config.Components.Terraform.Flags.Parallelism)
		assert.Equal(t, 8, *config.Components.Terraform.Flags.Parallelism)
		require.NotNil(t, config.Components.Terraform.Flags.Refresh)
		assert.True(t, *config.Components.Terraform.Flags.Refresh)
		// The env var must override the preconfigured CompactWarnings=true with false.
		assert.False(t, config.Components.Terraform.Flags.CompactWarnings)
	})
}

// TestProcessEnvVars_TerraformInit covers the 3 ATMOS_COMPONENTS_TERRAFORM_INIT_{MODE,
// RECONFIGURE,UPGRADE} env vars: valid values, case-insensitive normalization, and
// invalid values wrapping the matching sentinel error (errors.Is-checked per CLAUDE.md).
func TestProcessEnvVars_TerraformInit(t *testing.T) {
	// Isolate from the parent environment: clear all three init env vars before any subtest
	// sets its own value, so a stray ATMOS_COMPONENTS_TERRAFORM_INIT_* var in the ambient
	// environment (e.g. a developer's shell) can't leak into subtests that expect them unset.
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_MODE", "")
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_RECONFIGURE", "")
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_UPGRADE", "")

	t.Run("valid values are applied", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_MODE", "never")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_RECONFIGURE", "always")
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_UPGRADE", "always")

		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.NoError(t, err)

		assert.Equal(t, schema.TerraformInitModeNever, config.Components.Terraform.Init.Mode)
		assert.Equal(t, schema.TerraformInitReconfigureAlways, config.Components.Terraform.Init.Reconfigure)
		assert.Equal(t, schema.TerraformInitUpgradeAlways, config.Components.Terraform.Init.Upgrade)
	})

	t.Run("values are normalized (trimmed and lower-cased)", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_MODE", "  ALWAYS  ")

		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.NoError(t, err)

		assert.Equal(t, schema.TerraformInitModeAlways, config.Components.Terraform.Init.Mode)
	})

	t.Run("unset env vars leave the field unset", func(t *testing.T) {
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.NoError(t, err)

		assert.Empty(t, config.Components.Terraform.Init.Mode)
		assert.Empty(t, config.Components.Terraform.Init.Reconfigure)
		assert.Empty(t, config.Components.Terraform.Init.Upgrade)
	})

	t.Run("invalid ATMOS_COMPONENTS_TERRAFORM_INIT_MODE errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_MODE", "sometimes")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
		assert.True(t, errors.Is(err, errUtils.ErrInvalidInitMode))
	})

	t.Run("invalid ATMOS_COMPONENTS_TERRAFORM_INIT_RECONFIGURE errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_RECONFIGURE", "sometimes")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
		assert.True(t, errors.Is(err, errUtils.ErrInvalidInitReconfigure))
	})

	t.Run("invalid ATMOS_COMPONENTS_TERRAFORM_INIT_UPGRADE errors", func(t *testing.T) {
		t.Setenv("ATMOS_COMPONENTS_TERRAFORM_INIT_UPGRADE", "sometimes")
		config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
		err := processEnvVars(config)
		require.Error(t, err)
		assert.True(t, errors.Is(err, errUtils.ErrInvalidInitUpgrade))
	})
}

// TestSetFeatureFlags_InvalidInitEnumValues covers the CLI-flag-override validation path
// (setFeatureFlags) for the three tri-state init flags, using errors.Is per CLAUDE.md.
func TestSetFeatureFlags_InvalidInitEnumValues(t *testing.T) {
	tests := []struct {
		name string
		info schema.ConfigAndStacksInfo
		want error
	}{
		{name: "invalid init-mode", info: schema.ConfigAndStacksInfo{InitMode: "sometimes"}, want: errUtils.ErrInvalidInitMode},
		{name: "invalid init-reconfigure", info: schema.ConfigAndStacksInfo{InitReconfigure: "sometimes"}, want: errUtils.ErrInvalidInitReconfigure},
		{name: "invalid init-upgrade", info: schema.ConfigAndStacksInfo{InitUpgrade: "sometimes"}, want: errUtils.ErrInvalidInitUpgrade},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &schema.AtmosConfiguration{}
			err := setFeatureFlags(config, &tt.info)
			require.Error(t, err)
			assert.True(t, errors.Is(err, tt.want))
		})
	}
}

func TestFindAllStackConfigsInPathsForStack(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/stack-templates-2"

	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)

	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	// Unset env values after testing
	defer func() {
		err := os.Unsetenv("ATMOS_BASE_PATH")
		assert.NoError(t, err)
		err = os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
		assert.NoError(t, err)
	}()

	configAndStacksInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := InitCliConfig(configAndStacksInfo, true)
	assert.NoError(t, err)

	stackFiles, err := FindAllStackConfigsInPathsForStack(
		&atmosConfig,
		"nonprod",
		atmosConfig.IncludeStackAbsolutePaths,
		atmosConfig.ExcludeStackAbsolutePaths,
	)
	assert.NoError(t, err)
	assert.Equal(t, "deploy/nonprod.yaml", stackFiles.RelativePaths[0])
}

func TestFindAllStackConfigsInPaths(t *testing.T) {
	stacksPath := "../../tests/fixtures/scenarios/atmos-overrides-section"

	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)

	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	// Unset env values after testing
	defer func() {
		err := os.Unsetenv("ATMOS_BASE_PATH")
		assert.NoError(t, err)
		err = os.Unsetenv("ATMOS_CLI_CONFIG_PATH")
		assert.NoError(t, err)
	}()

	configAndStacksInfo := schema.ConfigAndStacksInfo{}
	atmosConfig, err := InitCliConfig(configAndStacksInfo, true)
	assert.NoError(t, err)

	_, relativePaths, err := FindAllStackConfigsInPaths(
		&atmosConfig,
		atmosConfig.IncludeStackAbsolutePaths,
		atmosConfig.ExcludeStackAbsolutePaths,
	)
	assert.NoError(t, err)
	assert.Equal(t, "deploy/dev.yaml", relativePaths[0])
	assert.Equal(t, "deploy/prod.yaml", relativePaths[1])
	assert.Equal(t, "deploy/sandbox.yaml", relativePaths[2])
	assert.Equal(t, "deploy/staging.yaml", relativePaths[3])
}

// TestProcessEnvVars_HelmfileClusterName verifies that the documented
// ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME and _CLUSTER_NAME_TEMPLATE variables
// override components.helmfile.cluster_name and cluster_name_template.
func TestProcessEnvVars_HelmfileClusterName(t *testing.T) {
	t.Setenv("ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME", "prod-cluster")
	t.Setenv("ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME_TEMPLATE", "{{ .vars.namespace }}-{{ .vars.stage }}-eks")

	config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
	config.Components.Helmfile.ClusterName = "from-config"
	config.Components.Helmfile.ClusterNameTemplate = "from-config-template"

	require.NoError(t, processEnvVars(config))
	assert.Equal(t, "prod-cluster", config.Components.Helmfile.ClusterName)
	assert.Equal(t, "{{ .vars.namespace }}-{{ .vars.stage }}-eks", config.Components.Helmfile.ClusterNameTemplate)
}

// TestProcessEnvVars_HelmfileClusterNameUnset verifies that configured values
// are kept when the cluster name variables are not set.
func TestProcessEnvVars_HelmfileClusterNameUnset(t *testing.T) {
	t.Setenv("ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME", "")
	t.Setenv("ATMOS_COMPONENTS_HELMFILE_CLUSTER_NAME_TEMPLATE", "")

	config := &schema.AtmosConfiguration{Schemas: make(map[string]interface{})}
	config.Components.Helmfile.ClusterName = "from-config"
	config.Components.Helmfile.ClusterNameTemplate = "from-config-template"

	require.NoError(t, processEnvVars(config))
	assert.Equal(t, "from-config", config.Components.Helmfile.ClusterName)
	assert.Equal(t, "from-config-template", config.Components.Helmfile.ClusterNameTemplate)
}

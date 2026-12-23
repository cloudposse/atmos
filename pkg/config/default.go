package config

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/pkg/errors"
	"github.com/samber/lo"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/version"
)

var (
	NotFound = errors.New("\n'atmos.yaml' CLI config was not found in any of the searched paths: system dir, home dir, current dir, ENV vars." +
		"\nYou can download a sample config and adapt it to your requirements from " +
		"https://raw.githubusercontent.com/cloudposse/atmos/main/examples/quick-start-advanced/atmos.yaml")

	defaultCliConfig = schema.AtmosConfiguration{
		Default:  true,
		BasePath: ".",
		Cast: &schema.CastConfig{
			Recording: &schema.CastRecordingConfig{
				Width:  120,
				Height: 36,
			},
		},
		Stacks: schema.Stacks{
			BasePath:    "stacks",
			NamePattern: "{tenant}-{environment}-{stage}",
			IncludedPaths: []string{
				"orgs/**/*",
			},
			ExcludedPaths: []string{
				"**/_defaults.yaml",
			},
		},
		Components: schema.Components{
			Terraform: schema.Terraform{
				BasePath:                "components/terraform",
				ApplyAutoApprove:        false,
				DeployRunInit:           true,
				InitRunReconfigure:      true,
				AutoGenerateBackendFile: true,
				AppendUserAgent:         fmt.Sprintf("Atmos/%s (Cloud Posse; +https://atmos.tools)", version.Version),
				PluginCache:             true, // Enabled by default for zero-config performance.
				PluginCacheDir:          "",   // Empty = use XDG default (~/.cache/atmos/terraform/plugins).
				Init: schema.TerraformInit{
					PassVars: false,
					Mode:     schema.TerraformInitModeAuto,
					// Reconfigure is deliberately left unset (not "auto"), unlike Mode/Upgrade
					// above: EffectiveInitReconfigure's legacy fallback (InitRunReconfigure, set
					// above) needs Init.Reconfigure to be genuinely empty to distinguish "unset"
					// from an explicit choice -- see EffectiveInitReconfigure's doc comment and
					// setDefaultConfiguration's matching omission in load.go. Setting it here would
					// make ATMOS_COMPONENTS_TERRAFORM_INIT_RUN_RECONFIGURE/--init-run-reconfigure
					// silently stop working whenever no atmos.yaml is found (mergeDefaultConfig is
					// the only place this struct is used).
					//
					// Auto since 2026-09-12 (journaled in pkg/edition); a project pinned to an
					// earlier edition gets "never" restored -- see EffectiveInitUpgrade's doc comment.
					Upgrade: schema.TerraformInitUpgradeAuto,
				},
				// Fallback since 2026-10-01 (journaled in pkg/edition); a project pinned to an
				// earlier edition gets "always" restored.
				Mocks: schema.TerraformMocks{
					Mode: schema.TerraformMocksModeFallback,
				},
				Plan: schema.TerraformPlan{
					SkipPlanfile: false,
				},
				Workspace: schema.WorkspaceConfig{
					PrefixSeparator: "-", // Character used in place of '/' in auto-generated backend key prefixes.
				},
			},
			// The helm and kubernetes base_path defaults (components/<type>) are set in
			// setDefaultConfiguration so an earlier edition pin can roll them back. Helmfile keeps
			// its built-in default here: with no atmos.yaml there is nothing to set base_path, and
			// Helmfile commands reject an empty base_path.
			Helmfile: schema.Helmfile{
				BasePath:              "components/helmfile",
				KubeconfigPath:        "",
				HelmAwsProfilePattern: "", // Deprecated: kept for backward compatibility, use --identity flag.
				ClusterNamePattern:    "", // Deprecated: kept for backward compatibility, use ClusterNameTemplate.
				ClusterNameTemplate:   "",
				ClusterName:           "",
				UseEKS:                false, // Changed from true to false - EKS is now opt-in.
			},
			Packer: schema.Packer{
				BasePath: "components/packer",
				Command:  "packer",
			},
			Kubernetes: schema.Kubernetes{
				Provider:          "kubectl",
				AutoGenerateFiles: false,
			},
			Container: schema.ContainerComponentsConfig{
				BasePath: "components/container",
			},
		},
		Settings: schema.AtmosSettings{
			Experimental:      "warn-daily",
			ListMergeStrategy: "replace",
			Terminal: schema.Terminal{
				// Unlimited by default: 0 means "use the live detected terminal width".
				// Baking GetTerminalWidth() here froze the width measured at package
				// init (before TTY setup — typically 78) and clamped all rendering.
				MaxWidth: 0,
				Pager:    "false", // Disabled by default since PR #1642 (journaled in pkg/edition); previously "less" here contradicted setDefaultConfiguration.
				Unicode:  true,
				Help:     schema.HelpSettings{Filter: true}, // Focused --help by default since PR #2762 (journaled in pkg/edition).
				Mask:     schema.MaskSettings{Enabled: true},
				SyntaxHighlighting: schema.SyntaxHighlighting{
					Enabled:     true,
					Formatter:   "terminal",
					Theme:       "dracula",
					LineNumbers: true,
					Wrap:        false,
				},
			},
		},
		Workflows: schema.Workflows{
			BasePath: "stacks/workflows",
		},
		Logs: schema.Logs{
			File:  "/dev/stderr",
			Level: "Warning",
		},
		Schemas: map[string]interface{}{
			"jsonschema": schema.ResourcePath{
				BasePath: "stacks/schemas/jsonschema",
			},
			"opa": schema.ResourcePath{
				BasePath: "stacks/schemas/opa",
			},
		},
		Templates: schema.Templates{
			Settings: schema.TemplatesSettings{
				Enabled: true,
				Sprig: schema.TemplatesSettingsSprig{
					Enabled: true,
				},
				Gomplate: schema.TemplatesSettingsGomplate{
					Enabled:     true,
					Datasources: make(map[string]schema.TemplatesSettingsGomplateDatasource),
				},
			},
		},
		Initialized: true,
		Toolchain: schema.Toolchain{
			UseLockFile: true, // Changed from false to true since PR toolchain-lockfile-default (journaled in pkg/edition).
			// Install is intentionally unset: toolchain.install is journaled in pkg/edition and its
			// default lives in setDefaultConfiguration, so an edition pin can roll it back.
		},
		Version: schema.Version{
			Check: schema.VersionCheck{
				Enabled:   true,
				Timeout:   1000,
				Frequency: "daily",
			},
		},
		Docs: schema.Docs{
			// Even if these fields are deprecated, initialize them with valid values.
			Generate: map[string]schema.DocsGenerate{
				"readme": {
					BaseDir:  ".",
					Input:    []any{"./README.yaml"},
					Template: "https://raw.githubusercontent.com/cloudposse/.github/5a599e3b929f871f333cb9681a721d26b237d8de/README.md.gotmpl",
					Output:   "./README.md",
					Terraform: schema.TerraformDocsReadmeSettings{
						Source:        "src/",
						Enabled:       false,
						Format:        "markdown",
						ShowProviders: lo.ToPtr(false),
						ShowInputs:    lo.ToPtr(true),
						ShowOutputs:   lo.ToPtr(true),
						SortBy:        "name",
						HideEmpty:     false,
						IndentLevel:   2,
					},
				},
			},
		},
	}
)

// mergeDefaultConfig merges the contents of defaultCliConfig into the
// current Viper instance if no other configuration file was located.
func mergeDefaultConfig(v *viper.Viper) error {
	j, err := json.Marshal(defaultCliConfig)
	if err != nil {
		return err
	}
	reader := bytes.NewReader(j)
	return v.MergeConfig(reader)
}

package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/global"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Package-level function variables for testing (can be replaced in tests).
var (
	initCliConfigFunc          = cfg.InitCliConfig
	mergeAuthFunc              = auth.MergeComponentAuthFromConfig
	createAuthFunc             = auth.CreateAndAuthenticateManager
	describeComponentFunc      = executeDescribeComponentDefault
	describeTypedComponentFunc = executeDescribeTypedComponentDefault
	provisionSourceFunc        = source.Provision
)

// executeDescribeComponentDefault is the default implementation for describing components.
func executeDescribeComponentDefault(component, stack string) (map[string]any, error) {
	return executeDescribeTypedComponentDefault("", component, stack)
}

// executeDescribeTypedComponentDefault restricts lookup to the source command's provider.
// Go templates are rendered so a source URI or version built from stack variables
// resolves to its real value; YAML functions are not evaluated. Only the sections the
// source commands read (and the values they reference) are rendered, so an unrelated
// deployment input cannot block source discovery.
func executeDescribeTypedComponentDefault(componentType, component, stack string) (map[string]any, error) {
	return e.ExecuteDescribeComponent(&e.ExecuteDescribeComponentParams{
		Component:            component,
		ComponentType:        componentType,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: false,
		Skip:                 nil,
		AuthManager:          nil,
		ErrorOptions:         e.DescribeStacksErrorOptions{EvaluationPaths: sourceEvaluationPaths()},
	})
}

// sourceEvaluationPaths returns the component sections the source commands read.
// Values referenced from these sections (for example `{{ .vars.version }}`) are
// rendered as dependencies of the section that uses them.
func sourceEvaluationPaths() [][]string {
	return [][]string{
		{cfg.SourceSectionName},
		{cfg.MetadataSectionName},
		{cfg.AuthSectionName},
		{cfg.ProvisionSectionName},
		{cfg.BackendSectionName},
	}
}

// CommonOptions contains the standard flags shared by all source commands.
type CommonOptions struct {
	global.Flags
	Stack    string
	Identity string
	Force    bool
}

// ParseCommonFlags parses common flags (stack, identity, force) using StandardParser with Viper precedence.
func ParseCommonFlags(cmd *cobra.Command, parser *flags.StandardParser) (*CommonOptions, error) {
	defer perf.Track(nil, "source.cmd.ParseCommonFlags")()

	v := viper.GetViper()
	if err := parser.BindFlagsToViper(cmd, v); err != nil {
		return nil, err
	}

	globalFlags := flags.ParseGlobalFlags(cmd, v)
	opts := &CommonOptions{
		Flags:    globalFlags,
		Stack:    v.GetString("stack"),
		Identity: globalFlags.Identity.Value(),
		Force:    v.GetBool("force"),
	}

	if opts.Stack == "" {
		return nil, errUtils.Build(errUtils.ErrRequiredFlagNotProvided).
			WithExplanation("--stack flag is required").
			Err()
	}

	return opts, nil
}

// InitConfigAndAuth initializes Atmos configuration and optional authentication.
// Returns atmosConfig, authContext, and error.
// The globalFlags parameter wires CLI global flags (--base-path, --config, --config-path, --profile)
// to the configuration loader.
func InitConfigAndAuth(component, stack, identity string, globalFlags *global.Flags) (*schema.AtmosConfiguration, *schema.AuthContext, error) {
	defer perf.Track(nil, "source.cmd.InitConfigAndAuth")()

	return initConfigAndAuth("", component, stack, identity, globalFlags)
}

// initConfigAndAuth uses the command's provider for component-level authentication.
func initConfigAndAuth(componentType, component, stack, identity string, globalFlags *global.Flags) (*schema.AtmosConfiguration, *schema.AuthContext, error) {
	// Build config info with global flag values.
	configInfo := schema.ConfigAndStacksInfo{
		ComponentFromArg: component,
		ComponentType:    componentType,
		Stack:            stack,
	}

	// Wire global flags to config info if provided.
	if globalFlags != nil {
		configInfo.AtmosBasePath = globalFlags.BasePath
		configInfo.AtmosConfigFilesFromArg = globalFlags.Config
		configInfo.AtmosConfigDirsFromArg = globalFlags.ConfigPath
		configInfo.ProfilesFromArg = globalFlags.Profile
	}

	// Load atmos configuration.
	atmosConfig, err := initCliConfigFunc(configInfo, false)
	if err != nil {
		return nil, nil, fmt.Errorf("component=%s stack=%s: %w", component, stack, errors.Join(errUtils.ErrFailedToInitConfig, err))
	}

	// Load component configuration to get component-level auth settings.
	componentConfig, err := describeSourceComponent(componentType, component, stack)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load component config: %w", err)
	}

	// Merge component auth with global auth (component auth takes precedence).
	mergedAuthConfig, err := mergeAuthFunc(&atmosConfig.Auth, componentConfig, &atmosConfig, cfg.AuthSectionName)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to merge component auth: %w", err)
	}

	// Create AuthManager with merged config (auto-selects component's default identity if present).
	authManager, err := createAuthFunc(cfg.NormalizeIdentityValue(identity), mergedAuthConfig, cfg.IdentityFlagSelectValue)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create auth manager: %w", err)
	}

	// Get AuthContext from AuthManager.
	var authContext *schema.AuthContext
	if authManager != nil {
		stackInfo := authManager.GetStackInfo()
		if stackInfo != nil {
			authContext = stackInfo.AuthContext
		}
	}

	return &atmosConfig, authContext, nil
}

// DescribeComponent returns the component configuration from stack.
func DescribeComponent(component, stack string) (map[string]any, error) {
	defer perf.Track(nil, "source.cmd.DescribeComponent")()

	return describeComponentFunc(component, stack)
}

// describeSourceComponent preserves untyped lookup for legacy helper callers while source commands select their provider.
func describeSourceComponent(componentType, component, stack string) (map[string]any, error) {
	if componentType == "" {
		return DescribeComponent(component, stack)
	}
	return describeTypedComponentFunc(componentType, component, stack)
}

// ProvisionSourceOptions holds parameters for provisioning a component source.
type ProvisionSourceOptions struct {
	AtmosConfig     *schema.AtmosConfiguration
	ComponentType   string // "terraform", "helmfile", "packer"
	Component       string
	Stack           string
	ComponentConfig map[string]any
	AuthContext     *schema.AuthContext
	Force           bool
}

// ProvisionSource vendors a component source based on the source configuration.
func ProvisionSource(ctx context.Context, opts *ProvisionSourceOptions) error {
	defer perf.Track(opts.AtmosConfig, "source.cmd.ProvisionSource")()

	return provisionSourceFunc(ctx, &source.ProvisionParams{
		AtmosConfig:     opts.AtmosConfig,
		ComponentType:   opts.ComponentType,
		Component:       opts.Component,
		Stack:           opts.Stack,
		ComponentConfig: opts.ComponentConfig,
		AuthContext:     opts.AuthContext,
		Force:           opts.Force,
	})
}

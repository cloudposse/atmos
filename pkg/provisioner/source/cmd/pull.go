package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/global"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/ui"
)

// pullMissingSourceHint is the hint shown when `source pull` targets a component without source.
const pullMissingSourceHint = "Add source to the component configuration in your stack manifest"

// PullCommand creates a pull command for the given component type.
func PullCommand(cfg *Config) *cobra.Command {
	return PullCommandWithIdentity(cfg, flags.WithIdentityFlag())
}

// PullCommandWithIdentity lets a parent command reserve its inventory shorthand
// while retaining the same identity selection and provisioning logic.
func PullCommandWithIdentity(cfg *Config, identity flags.Option) *cobra.Command {
	parser := flags.NewStandardParser(
		flags.WithStackFlag(),
		identity,
		flags.WithBoolFlag("force", "f", false, "Force re-vendor even if component directory exists"),
	)

	cmd := &cobra.Command{
		Annotations: map[string]string{sourceComponentTypeAnnotation: cfg.ComponentType},
		Use:         "pull [component]",
		Short:       fmt.Sprintf("Vendor %s component source from source configuration", cfg.TypeLabel),
		Long: fmt.Sprintf(`Vendor a %s component source based on source configuration.

This command downloads the component source from the URI specified in the source field
and places it in the appropriate component directory. The source can be any go-getter
compatible URI (git, s3, http, oci, etc.).

If the component is already vendored, it will be skipped unless --force is specified.

If component is not specified, prompts interactively for selection.`, cfg.TypeLabel),
		Example: fmt.Sprintf(`  # Vendor component source (skipped if the target directory already exists)
  atmos %s source pull vpc --stack dev

  # Force re-vendor even if already vendored
  atmos %s source pull vpc --stack dev --force

  # Interactive: prompts for component and stack
  atmos %s source pull`, cfg.CLI(), cfg.CLI(), cfg.CLI()),
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return executePull(cmd, args, cfg, parser)
		},
	}

	cmd.DisableFlagParsing = false
	parser.RegisterFlags(cmd)

	if err := parser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	return cmd
}

func executePull(cmd *cobra.Command, args []string, cfg *Config, parser *flags.StandardParser) error {
	defer perf.Track(nil, fmt.Sprintf("source.%s.pull.RunE", cfg.ComponentType))()

	// Parse flags without validation.
	v := viper.GetViper()
	if err := parser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	// Get component from args or prompt.
	var component string
	if len(args) > 0 {
		component = args[0]
	} else {
		var promptErr error
		component, promptErr = PromptForComponent(cmd)
		if err := HandlePromptError(promptErr, "component"); err != nil {
			return err
		}
	}

	// Validate component is provided.
	if component == "" {
		return errUtils.Build(errUtils.ErrInvalidPositionalArgs).
			WithExplanation("component argument is required").
			Err()
	}

	stack := v.GetString("stack")

	// Prompt for stack if not provided.
	if stack == "" {
		var promptErr error
		stack, promptErr = PromptForStack(cmd, component)
		if err := HandlePromptError(promptErr, "stack"); err != nil {
			return err
		}
	}

	// Validate stack is provided.
	if stack == "" {
		return errUtils.Build(errUtils.ErrRequiredFlagNotProvided).
			WithExplanation("--stack flag is required").
			Err()
	}

	if sourceDryRun(cmd) {
		return dryRunPull(cmd, cfg, component, stack)
	}

	opts := &CommonOptions{
		Flags:    flags.ParseGlobalFlags(cmd, v),
		Stack:    stack,
		Identity: v.GetString("identity"),
		Force:    v.GetBool("force"),
	}

	// Initialize config and auth with global flags.
	atmosConfig, authContext, err := initConfigAndAuth(cfg.ComponentType, component, opts.Stack, opts.Identity, &opts.Flags)
	if err != nil {
		return err
	}

	// Get component configuration.
	componentConfig, err := describeSourceComponent(cfg.ComponentType, component, opts.Stack)
	if err != nil {
		return errUtils.Build(errUtils.ErrDescribeComponent).
			WithCause(err).
			WithContext("component", component).
			WithContext("stack", opts.Stack).
			Err()
	}

	// Check if source is configured.
	if !source.HasSource(componentConfig) {
		return errUtils.Build(errUtils.ErrSourceMissing).
			WithContext("component", component).
			WithContext("stack", opts.Stack).
			WithHint(pullMissingSourceHint).
			Err()
	}

	// Provision the source using command context for cancellation propagation.
	return ProvisionSource(cmd.Context(), &ProvisionSourceOptions{
		AtmosConfig:     atmosConfig,
		ComponentType:   cfg.ComponentType,
		Component:       component,
		Stack:           opts.Stack,
		ComponentConfig: componentConfig,
		AuthContext:     authContext,
		Force:           opts.Force,
	})
}

// dryRunPull runs the validation of a real pull (config, component exists, declares source,
// destination resolvable) without authenticating or touching the filesystem.
func dryRunPull(cmd *cobra.Command, cfg *Config, component, stack string) error {
	atmosConfig, componentConfig, err := loadSourceComponent(cfg.ComponentType, component, stack, globalFlagsFor(cmd), pullMissingSourceHint)
	if err != nil {
		return err
	}
	// Preview only resolves a path. Publication checks ownership under the checkout lock.
	target, err := source.ResolveProvisionPath(atmosConfig, cfg.ComponentType, component, componentConfig)
	if err != nil {
		return errUtils.Build(errUtils.ErrSourceProvision).
			WithCause(err).
			WithContext("component", component).
			WithContext("stack", stack).
			Err()
	}
	ui.Info(fmt.Sprintf("Dry run: would pull source for %s in stack %s to %s", component, stack, target.Dir))
	return nil
}

// globalFlagsFor parses the global flags of cmd.
func globalFlagsFor(cmd *cobra.Command) *global.Flags {
	parsed := flags.ParseGlobalFlags(cmd, viper.GetViper())
	return &parsed
}

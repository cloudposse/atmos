package helm

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/component"
	nativehelm "github.com/cloudposse/atmos/pkg/component/helm"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/stack/lifecycle"
	"github.com/cloudposse/atmos/pkg/tags"
)

const (
	flagOutput      = "output"
	flagAll         = "all"
	flagAffected    = "affected"
	flagWait        = "wait"
	flagLabels      = "labels"
	flagKubeVersion = "kube-version"
	flagAPIVersions = "api-versions"
	// The valueTrue const is the string representation of a set boolean flag.
	valueTrue      = "true"
	helmValuesName = "values"
)

var singleReleaseFlags = []string{nativehelm.ReviewDigestFileFlag, nativehelm.RequireReviewDigestFlag, nativehelm.OperationResultFileFlag}

var helmValueOverrideFlags = []string{
	helmValuesName,
	"set",
	"set-string",
	"set-file",
	"set-json",
	"set-literal",
}

var helmParser *flags.StandardParser

var (
	helmInitCliConfig     = cfg.InitCliConfig
	helmDescribeStacks    = e.ExecuteDescribeStacks
	helmListAllComponents = component.ListAllComponents
)

var helmCmd = &cobra.Command{
	Use:   "helm",
	Short: "Manage native Helm components",
	Long:  "Render, diff, apply, and delete native Helm Atmos components using the Helm Go SDK. Supports local, remote-repository, and OCI charts.",
	RunE: func(cmd *cobra.Command, _ []string) error {
		return cmd.Usage()
	},
}

const lifecycleComponentKind = "helm"

func init() {
	planHandler := lifecycle.NativeHandler(lifecycleComponentKind, "plan")
	planHandler.HookEvents = []string{"before.helm.diff", "after.helm.diff"}
	lifecycle.MustRegister(lifecycleComponentKind, lifecycle.PlanEvent, planHandler)
	deployHandler := lifecycle.NativeHandler(lifecycleComponentKind, "deploy")
	deployHandler.HookEvents = []string{"before.helm.deploy", "after.helm.deploy"}
	lifecycle.MustRegister(lifecycleComponentKind, lifecycle.Deploy, deployHandler)
	destroyHandler := lifecycle.NativeHandler(lifecycleComponentKind, "destroy")
	destroyHandler.HookEvents = []string{"before.helm.delete", "after.helm.delete"}
	lifecycle.MustRegister(lifecycleComponentKind, lifecycle.Destroy, destroyHandler)

	helmParser = flags.NewStandardParser(flags.WithStackFlag(), flags.WithDryRunFlag())
	helmParser.RegisterPersistentFlags(helmCmd)

	if err := helmParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	templateCmd := newOperationCommand("template", "Render Helm chart manifests")
	templateCmd.Aliases = []string{"render"}
	helmCmd.AddCommand(templateCmd)
	helmCmd.AddCommand(newOperationCommand("diff", "Show changes a Helm apply would make"))
	helmCmd.AddCommand(newOperationCommand("plan", "Preview changes a Helm apply would make"))
	helmCmd.AddCommand(newOperationCommand(helmValuesName, "Show resolved Helm values as formatted YAML"))
	helmCmd.AddCommand(newOperationCommand("apply", "Install or upgrade a Helm release"))
	helmCmd.AddCommand(newOperationCommand("deploy", "Deploy a Helm release"))
	helmCmd.AddCommand(newOperationCommand("delete", "Uninstall a Helm release"))
	helmCmd.AddCommand(newRepoCommand())

	internal.Register(
		&CommandProvider{},
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/helm/usage"),
		internal.WithExample("examples/helm", "Helm"),
	)
}

// CommandProvider registers the helm command with the command registry.
type CommandProvider struct{}

func (p *CommandProvider) GetCommand() *cobra.Command {
	return helmCmd
}

func (p *CommandProvider) GetName() string { return "helm" }

func (p *CommandProvider) GetGroup() string { return "Core Stack Commands" }

func (p *CommandProvider) GetAliases() []internal.CommandAlias { return nil }

func (p *CommandProvider) GetFlagsBuilder() flags.Builder { return nil }

func (p *CommandProvider) GetPositionalArgsBuilder() *flags.PositionalArgsBuilder { return nil }

func (p *CommandProvider) GetCompatibilityFlags() map[string]compat.CompatibilityFlag { return nil }

func (p *CommandProvider) IsExperimental() bool { return true }

func newOperationCommand(name, short string) *cobra.Command {
	var parser *flags.StandardParser
	cmd := &cobra.Command{
		Use:   name + " [component]",
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			parsed, err := parser.Parse(cmd.Context(), args)
			if err != nil {
				return err
			}
			return runOperation(cmd, name, parsed.GetPositionalArgs())
		},
	}

	options := operationFlagOptions(name)
	if name == "delete" {
		cmd.Aliases = append(cmd.Aliases, "destroy")
	}
	options = append(options, flags.WithConditionalPositionalArgPrompt(
		"component",
		"Choose a Helm component",
		componentArgCompletion,
		func(_ *flags.ParsedConfig) bool { return !hasSelectionFlags(cmd) },
	))
	parser = flags.NewStandardParser(options...)
	argsBuilder := flags.NewPositionalArgsBuilder()
	argsBuilder.AddArg(&flags.PositionalArgSpec{
		Name:           "component",
		Description:    "Helm component",
		Required:       true,
		TargetField:    "Component",
		CompletionFunc: componentArgCompletion,
		PromptTitle:    "Choose a Helm component",
	})
	specs, _, usage := argsBuilder.Build()
	parser.SetPositionalArgs(specs, validateOperationArgs, usage)
	parser.RegisterFlags(cmd)
	if flag := cmd.Flags().Lookup(nativehelm.OperationResultFileFlag); flag != nil {
		flag.Hidden = true
	}
	cmd.ValidArgsFunction = componentArgCompletion
	if name == helmValuesName {
		cmd.Example = "  atmos helm values monitoring -s plat-ue2-dev --set image.tag=2026.09.09"
	}

	internal.RegisterCommandMetadata(
		cmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/helm/"+name),
	)
	return cmd
}

// operationFlagOptions returns the standard-parser options for a Helm operation
// command: the shared selection/affected flags plus operation-specific output and target flags.
func operationFlagOptions(name string) []flags.Option {
	options := []flags.Option{
		flags.WithBoolFlag("all", "", false, "Process all Helm components in dependency order."),
		flags.WithBoolFlag("affected", "", false, "Process affected Helm components in dependency order."),
		flags.WithBoolFlag("ci", "", false, "Enable CI mode for automated pipelines (writes job summary)."),
		flags.WithBoolFlag("include-dependents", "", false, "Include dependent components when processing affected Helm components."),
		flags.WithStringFlag("repo-path", "", "", "Path to the already cloned target repository to use as the affected baseline."),
		flags.WithStringFlag("base", "", "", "Git base ref or SHA to compare against for affected detection."),
		flags.WithStringFlag("ref", "", "", "Git ref to compare against for affected detection."),
		flags.WithStringFlag("sha", "", "", "Git SHA to compare against for affected detection."),
		flags.WithStringFlag("ssh-key", "", "", "Path to the SSH private key used to clone the target ref for affected detection."),
		flags.WithStringFlag("ssh-key-password", "", "", "Password for the SSH private key used to clone the target ref for affected detection."),
		flags.WithBoolFlag("clone-target-ref", "", false, "Clone the target ref instead of checking it out in the current repository for affected detection."),
		flags.WithStringSliceFlag("tags", "", nil, "Filter by tags (comma-separated, matches any): --tags=production,tier-1"),
		flags.WithStringArrayFlag(flagLabels, "", nil, "Filter by labels (comma-separated key=value or key:value pairs within an occurrence, and/or repeated, matches all): --labels=cost-center=platform,compliance=sox or --labels cost-center=platform --labels compliance=sox"),
	}
	if name == helmValuesName {
		// Values produces one pipeable YAML document, so unlike lifecycle
		// operations it intentionally accepts one component at a time.
		options = []flags.Option{flags.WithStackFlag()}
	}
	if name != helmValuesName {
		options = append([]flags.Option{flags.WithStringFlag("namespace", "n", "", "Override the component's target Kubernetes namespace.")}, options...)
	}

	if name == "template" {
		options = append(
			options,
			flags.WithStringFlag("output", "", "", "Write rendered manifests to a single multi-document YAML file."),
			flags.WithStringFlag("output-dir", "", "", "Write rendered manifests to a directory."),
			flags.WithBoolFlag("split", "", false, "Write one rendered manifest file per object. Requires --output-dir."),
		)
	}
	if operationSupportsValueOverrides(name) {
		options = append(
			options,
			flags.WithStringArrayFlag(helmValuesName, "f", nil, "Specify values in a YAML file or URL (can specify multiple)."),
			flags.WithStringArrayFlag("set", "", nil, "Set values on the command line (can specify multiple)."),
			flags.WithStringArrayFlag("set-string", "", nil, "Set STRING values on the command line (can specify multiple)."),
			flags.WithStringArrayFlag("set-file", "", nil, "Set values from files on the command line (can specify multiple)."),
			flags.WithStringArrayFlag("set-json", "", nil, "Set JSON values on the command line (can specify multiple)."),
			flags.WithStringArrayFlag("set-literal", "", nil, "Set literal STRING values on the command line (can specify multiple)."),
		)
	}
	deleting := name == string(nativehelm.OperationDelete)
	if !deleting && name != helmValuesName {
		options = append(
			options,
			flags.WithBoolFlag("dependency-update", "", false, "Update missing chart dependencies before rendering or applying."),
			flags.WithStringFlag(flagKubeVersion, "", "", "Kubernetes version for .Capabilities.KubeVersion in client-side renders (template, diff, external targets)."),
			flags.WithStringSliceFlag(flagAPIVersions, "", nil, "Kubernetes API versions for .Capabilities.APIVersions in client-side renders (comma-separated or repeated)."),
		)
	}

	directApply := name == "apply" || name == "deploy"
	preview := name == "diff" || name == "plan"
	if directApply || preview || deleting {
		options = append(options, flags.WithStringFlag(nativehelm.OperationResultFileFlag, "", "", "Write the single-component execution outcome to this file."))
	}
	if directApply {
		options = append(
			options,
			flags.WithStringFlag(nativehelm.RequireReviewDigestFlag, "", "", "Require this server-side review digest before modifying the Helm release."),
			flags.WithStringFlag("target", "", "", "Provision target to deliver to (e.g. a git deployment repository). Defaults to provision.default, otherwise the cluster."),
		)
	}
	if directApply || preview {
		options = append(
			options,
			flags.WithStringFlag("on-failure", "", "", "Failure action for the selected operation: uninstall or keep for install; rollback or keep for upgrade."),
			flags.WithBoolFlag("cleanup-on-failure", "", false, "Remove resources newly created during a failed upgrade."),
			flags.WithStringFlag(flagWait, "", "", "Wait strategy: watcher, hookOnly, or legacy. A bare --wait selects watcher; deprecated true/false map to watcher/hookOnly."),
			flags.WithNoOptDefVal(flagWait, "watcher"),
			flags.WithBoolFlag("wait-for-jobs", "", false, "Wait for Jobs in the release manifest."),
			flags.WithStringFlag("timeout", "", "", "Helm release-operation timeout (for example, 10m)."),
			flags.WithIntFlag("history-max", "", cfg.HelmDefaultMaxHistory, "Maximum release revisions to retain; 0 means unlimited."),
			flags.WithBoolFlag("no-hooks", "", false, "Disable Helm chart hooks."),
			flags.WithBoolFlag("skip-crds", "", false, "Do not install chart CRDs on first install."),
			flags.WithStringFlag("server-side-apply", "", "", "Apply method: auto, true, or false. A bare --server-side-apply selects true. Omit to use the Helm default."),
			flags.WithNoOptDefVal("server-side-apply", valueTrue),
			flags.WithBoolFlag("force-conflicts", "", false, "Resolve server-side apply field-ownership conflicts by overwriting the contested fields and becoming their sole manager (opt-in)."),
		)
	}
	if deleting {
		options = append(
			options,
			flags.WithStringFlag(flagWait, "", "", "Wait strategy: watcher, hookOnly, or legacy. A bare --wait selects watcher; deprecated true/false map to watcher/hookOnly."),
			flags.WithNoOptDefVal(flagWait, "watcher"),
			flags.WithStringFlag("timeout", "", "", "Helm uninstall timeout (for example, 10m)."),
			flags.WithBoolFlag("no-hooks", "", false, "Disable Helm chart hooks."),
		)
	}

	if preview {
		options = append(
			options,
			flags.WithStringFlag(nativehelm.ReviewDigestFileFlag, "", "", "Preview the real install or upgrade and write its SHA-256 review digest to a file."),
			flags.WithStringFlag("against", "", "", "Baseline to diff against: 'release' (the deployed release, default), or 'target[:<name>]' for the git deployment-repo provision target (offline)."),
			flags.WithStringFlag("from-manifest", "", "", "Diff against a local baseline manifest file instead of the cluster (offline)."),
			flags.WithIntFlag("context", "", 3, "Number of unchanged context lines to show around each change."),
		)
	}

	return options
}

func operationSupportsValueOverrides(name string) bool {
	switch name {
	case "template", "diff", "plan", helmValuesName, "apply", "deploy":
		return true
	default:
		return false
	}
}

func validateOperationArgs(cmd *cobra.Command, args []string) error {
	all, _ := cmd.Flags().GetBool(flagAll)
	affected, _ := cmd.Flags().GetBool(flagAffected)
	if all && affected {
		return errUtils.ErrHelmFlagsMutuallyExclusive
	}

	tagsFlag, _ := cmd.Flags().GetStringSlice("tags")
	labelsFlag, _ := cmd.Flags().GetStringArray(flagLabels)
	if _, err := tags.ParseLabelsFlag(labelsFlag); err != nil {
		return err
	}
	hasTagsOrLabels := len(tagsFlag) > 0 || len(labelsFlag) > 0

	if all || affected || hasTagsOrLabels {
		return validateSelectionFlags(cmd, args)
	}
	if len(args) != 1 {
		return errUtils.ErrHelmComponentArgRequired
	}
	return nil
}

func hasSelectionFlags(cmd *cobra.Command) bool {
	all, _ := cmd.Flags().GetBool(flagAll)
	affected, _ := cmd.Flags().GetBool(flagAffected)
	tagsFlag, _ := cmd.Flags().GetStringSlice("tags")
	labelsFlag, _ := cmd.Flags().GetStringArray(flagLabels)
	return all || affected || len(tagsFlag) > 0 || len(labelsFlag) > 0
}

// componentArgCompletion returns names for native Helm components, optionally
// limited to the selected stack.
func componentArgCompletion(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	info := buildConfigAndStacksInfo(cmd)
	atmosConfig, err := helmInitCliConfig(info, true)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	stacksMap, err := helmDescribeStacks(&atmosConfig, info.Stack, nil, []string{cfg.HelmComponentType}, nil, false, false, false, false, nil, nil)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	components, err := helmListAllComponents(context.Background(), cfg.HelmComponentType, stacksMap)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return components, cobra.ShellCompDirectiveNoFileComp
}

func validateSelectionFlags(cmd *cobra.Command, args []string) error {
	for _, flag := range singleReleaseFlags {
		if cmd.Flags().Changed(flag) {
			return fmt.Errorf("%w: --%s requires a single Helm component", errUtils.ErrInvalidConfig, flag)
		}
	}
	if len(args) != 0 {
		return errUtils.ErrHelmComponentArgWithSelection
	}
	if cmd.Name() == "template" {
		output, _ := cmd.Flags().GetString(flagOutput)
		outputDir, _ := cmd.Flags().GetString("output-dir")
		if output != "" || outputDir != "" {
			return errUtils.ErrHelmOutputSingleComponentOnly
		}
	}
	return nil
}

func runOperation(cmd *cobra.Command, subCommand string, args []string) error {
	info := initConfigAndStacksInfo(cmd, subCommand, args)
	provider := component.MustGetProvider(cfg.HelmComponentType)

	return provider.Execute(&component.ExecutionContext{
		Context:             cmd.Context(),
		ComponentType:       cfg.HelmComponentType,
		Component:           info.ComponentFromArg,
		Stack:               info.Stack,
		Command:             cfg.HelmComponentType,
		SubCommand:          subCommand,
		ConfigAndStacksInfo: info,
		Args:                args,
		Flags:               getOperationFlags(cmd),
	})
}

func getOperationFlags(cmd *cobra.Command) map[string]any {
	result := make(map[string]any)
	for _, name := range []string{"all", "affected", "ci", "include-dependents", "clone-target-ref"} {
		if flag := cmd.Flag(name); flag != nil {
			result[name] = flag.Value.String() == valueTrue
		}
	}
	for _, name := range []string{"repo-path", "base", "ref", "sha", "ssh-key", "ssh-key-password", "target", "against", "from-manifest"} {
		if flag := cmd.Flag(name); flag != nil {
			result[name] = flag.Value.String()
		}
	}
	for _, key := range singleReleaseFlags {
		if flag := cmd.Flag(key); flag != nil && flag.Changed {
			result[key] = flag.Value.String()
		}
	}
	if contextFlag := cmd.Flag("context"); contextFlag != nil {
		if n, err := strconv.Atoi(contextFlag.Value.String()); err == nil {
			result["context"] = n
		}
	}
	if outputFlag := cmd.Flag(flagOutput); outputFlag != nil {
		result[flagOutput] = outputFlag.Value.String()
	}
	if outputDirFlag := cmd.Flag("output-dir"); outputDirFlag != nil {
		result["output_dir"] = outputDirFlag.Value.String()
	}
	if splitFlag := cmd.Flag("split"); splitFlag != nil {
		result["split"] = splitFlag.Value.String() == valueTrue
	}
	if flag := cmd.Flag("namespace"); flag != nil && flag.Changed {
		result["namespace"] = flag.Value.String()
	}
	if flag := cmd.Flag("dependency-update"); flag != nil && flag.Changed {
		result[cfg.HelmDependencyUpdateSectionName] = flag.Value.String() == valueTrue
	}
	for _, name := range helmValueOverrideFlags {
		if flag := cmd.Flag(name); flag != nil && flag.Changed {
			if values, err := cmd.Flags().GetStringArray(name); err == nil {
				result[name] = values
			}
		}
	}
	addLifecycleOperationFlags(cmd, result)
	addCapabilityFlags(cmd, result)
	return result
}

// addCapabilityFlags forwards explicitly set --kube-version and --api-versions.
func addCapabilityFlags(cmd *cobra.Command, result map[string]any) {
	if flag := cmd.Flag(flagKubeVersion); flag != nil && flag.Changed {
		result[cfg.HelmKubeVersionSectionName] = flag.Value.String()
	}
	if flag := cmd.Flag(flagAPIVersions); flag != nil && flag.Changed {
		if values, err := cmd.Flags().GetStringSlice(flagAPIVersions); err == nil {
			result[cfg.HelmAPIVersionsSectionName] = values
		}
	}
}

func addLifecycleOperationFlags(cmd *cobra.Command, result map[string]any) {
	boolFlags := map[string]string{
		"wait-for-jobs":      cfg.HelmWaitJobsSectionName,
		"cleanup-on-failure": cfg.HelmCleanupOnFailureSectionName,
		"force-conflicts":    cfg.HelmForceConflictsSectionName,
	}
	if flag := cmd.Flag("on-failure"); flag != nil && flag.Changed {
		result[cfg.HelmOnFailureSectionName] = flag.Value.String()
	}
	for flagName, fieldName := range boolFlags {
		if flag := cmd.Flag(flagName); flag != nil && flag.Changed {
			result[fieldName] = flag.Value.String() == valueTrue
		}
	}
	if flag := cmd.Flag("no-hooks"); flag != nil && flag.Changed {
		result[cfg.HelmChartHooksSectionName] = flag.Value.String() != valueTrue
	}
	if flag := cmd.Flag("skip-crds"); flag != nil && flag.Changed {
		if flag.Value.String() == valueTrue {
			result[cfg.HelmCRDsSectionName] = "skip"
		} else {
			result[cfg.HelmCRDsSectionName] = "create"
		}
	}
	stringFlags := map[string]string{
		flagWait:            cfg.HelmWaitStrategySectionName,
		"timeout":           cfg.HelmTimeoutSectionName,
		"server-side-apply": cfg.HelmServerSideApplySectionName,
	}
	for flagName, fieldName := range stringFlags {
		if flag := cmd.Flag(flagName); flag != nil && flag.Changed {
			result[fieldName] = flag.Value.String()
		}
	}
	if flag := cmd.Flag("history-max"); flag != nil && flag.Changed {
		if value, err := strconv.Atoi(flag.Value.String()); err == nil {
			result[cfg.HelmHistoryMaxSectionName] = value
		}
	}
}

func buildConfigAndStacksInfo(cmd *cobra.Command) schema.ConfigAndStacksInfo {
	v := viper.GetViper()
	globalFlags := flags.ParseGlobalFlags(cmd, v)

	info := schema.ConfigAndStacksInfo{
		AtmosBasePath:           globalFlags.BasePath,
		AtmosConfigFilesFromArg: globalFlags.Config,
		AtmosConfigDirsFromArg:  globalFlags.ConfigPath,
		Identity:                cfg.NormalizeIdentityValue(globalFlags.Identity.Value()),
		ProfilesFromArg:         globalFlags.Profile,
		ProcessTemplates:        true,
		ProcessFunctions:        true,
	}

	if stackFlag := cmd.Flag("stack"); stackFlag != nil && stackFlag.Value.String() != "" {
		info.Stack = stackFlag.Value.String()
	}
	if dryRunFlag := cmd.Flag("dry-run"); dryRunFlag != nil && dryRunFlag.Value.String() == valueTrue {
		info.DryRun = true
	}
	if allFlag := cmd.Flag(flagAll); allFlag != nil && allFlag.Value.String() == valueTrue {
		info.All = true
	}
	if affectedFlag := cmd.Flag(flagAffected); affectedFlag != nil && affectedFlag.Value.String() == valueTrue {
		info.Affected = true
	}
	if tagsSlice, err := cmd.Flags().GetStringSlice("tags"); err == nil {
		info.Tags = tags.ParseTagsFlag(strings.Join(tagsSlice, ","))
	}
	if labelsSlice, err := cmd.Flags().GetStringArray(flagLabels); err == nil {
		// Error ignored: validateOperationArgs already rejected malformed --labels before RunE.
		info.Labels, _ = tags.ParseLabelsFlag(labelsSlice)
	}

	return info
}

func initConfigAndStacksInfo(cmd *cobra.Command, subCommand string, args []string) schema.ConfigAndStacksInfo {
	info := buildConfigAndStacksInfo(cmd)
	info.ComponentType = cfg.HelmComponentType
	info.SubCommand = subCommand
	info.CliArgs = []string{cfg.HelmComponentType, subCommand}
	if len(args) > 0 {
		info.ComponentFromArg = args[0]
	}
	return info
}

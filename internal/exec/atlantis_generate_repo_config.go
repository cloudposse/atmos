package exec

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// ExecuteAtlantisGenerateRepoConfigCmd executes 'atlantis generate repo-config' command.
func ExecuteAtlantisGenerateRepoConfigCmd(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "exec.ExecuteAtlantisGenerateRepoConfigCmd")()

	info, err := ProcessCommandLineArgs("", cmd, args, nil)
	if err != nil {
		return err
	}

	atmosConfig, err := cfg.InitCliConfig(info, true)
	if err != nil {
		return err
	}

	flags := cmd.Flags()

	outputPath, err := flags.GetString("output-path")
	if err != nil {
		return err
	}

	opts, err := atlantisOptionsFromFlags(flags)
	if err != nil {
		return err
	}

	if !ci.ModeEnabled(cmd) {
		opts.chooseTemplate = chooseAtlantisTemplate
	}

	affectedOnly, err := flags.GetBool("affected-only")
	if err != nil {
		return err
	}

	ref, err := flags.GetString("ref")
	if err != nil {
		return err
	}

	sha, err := flags.GetString("sha")
	if err != nil {
		return err
	}

	repoPath, err := flags.GetString("repo-path")
	if err != nil {
		return err
	}

	sshKeyPath, err := flags.GetString("ssh-key")
	if err != nil {
		return err
	}

	sshKeyPassword, err := flags.GetString("ssh-key-password")
	if err != nil {
		return err
	}

	// If the flag `--affected-only=true` is passed, find the affected components and stacks
	if affectedOnly {
		cloneTargetRef, err := flags.GetBool("clone-target-ref")
		if err != nil {
			return err
		}

		return executeAtlantisGenerateRepoConfigAffectedOnly(outputPath, opts, &DescribeAffectedCmdArgs{
			CLIConfig:            &atmosConfig,
			Ref:                  ref,
			SHA:                  sha,
			RepoPath:             repoPath,
			SSHKeyPath:           sshKeyPath,
			SSHKeyPassword:       sshKeyPassword,
			CloneTargetRef:       cloneTargetRef,
			ProcessTemplates:     true,
			ProcessYamlFunctions: true,
		})
	}

	return executeAtlantisGenerateRepoConfig(&atmosConfig, outputPath, opts)
}

func atlantisOptionsFromFlags(flags *pflag.FlagSet) (*atlantisGenerationOptions, error) {
	const comma = ","
	configTemplateName, err := flags.GetString("config-template")
	if err != nil {
		return nil, err
	}

	projectTemplateName, err := flags.GetString("project-template")
	if err != nil {
		return nil, err
	}

	stacksCsv, err := flags.GetString("stacks")
	if err != nil {
		return nil, err
	}
	var stacks []string
	if stacksCsv != "" {
		stacks = strings.Split(stacksCsv, comma)
	}

	componentsCsv, err := flags.GetString("components")
	if err != nil {
		return nil, err
	}
	var components []string
	if componentsCsv != "" {
		components = strings.Split(componentsCsv, comma)
	}

	selectors, err := atlantisSelectorsFromFlags(flags)
	if err != nil {
		return nil, err
	}
	return &atlantisGenerationOptions{
		configTemplate:  configTemplateName,
		projectTemplate: projectTemplateName,
		stacks:          stacks,
		components:      components,
		selectors:       selectors,
	}, nil
}

func atlantisSelectorsFromFlags(flags *pflag.FlagSet) (AffectedFilter, error) {
	const comma = ","
	tagValues, err := flags.GetStringSlice("tags")
	if err != nil {
		return AffectedFilter{}, err
	}
	tagSelectors := tags.ParseTagsFlag(strings.Join(tagValues, comma))
	if len(tagSelectors) == 0 && (flags.Changed("tag") || flags.Changed("tags")) {
		return AffectedFilter{}, fmt.Errorf("%w: empty --tag/--tags selector, expected at least one tag", errUtils.ErrInvalidFlag)
	}
	labelValues, err := flags.GetStringArray("labels")
	if err != nil {
		return AffectedFilter{}, err
	}
	labels, err := tags.ParseLabelsFlagFrom(strings.Join(labelValues, comma), "--label/--labels")
	if err != nil {
		return AffectedFilter{}, err
	}
	if len(labels) == 0 && (flags.Changed("label") || flags.Changed("labels")) {
		return AffectedFilter{}, fmt.Errorf("%w: empty --label/--labels selector, expected key=value or key:value", errUtils.ErrInvalidFlag)
	}
	return AffectedFilter{Tags: tagSelectors, Labels: labels}, nil
}

// ExecuteAtlantisGenerateRepoConfigAffectedOnly generates repository configuration for Atlantis only for the affected components and stacks.
func ExecuteAtlantisGenerateRepoConfigAffectedOnly(
	atmosConfig *schema.AtmosConfiguration,
	outputPath string,
	configTemplateName string,
	projectTemplateName string,
	ref string,
	sha string,
	repoPath string,
	sshKeyPath string,
	sshKeyPassword string,
	cloneTargetRef bool,
	stack string,
) error {
	defer perf.Track(atmosConfig, "exec.ExecuteAtlantisGenerateRepoConfigAffectedOnly")()

	opts := &atlantisGenerationOptions{configTemplate: configTemplateName, projectTemplate: projectTemplateName}
	return executeAtlantisGenerateRepoConfigAffectedOnly(outputPath, opts, &DescribeAffectedCmdArgs{
		CLIConfig:            atmosConfig,
		Ref:                  ref,
		SHA:                  sha,
		RepoPath:             repoPath,
		SSHKeyPath:           sshKeyPath,
		SSHKeyPassword:       sshKeyPassword,
		CloneTargetRef:       cloneTargetRef,
		Stack:                stack,
		ProcessTemplates:     true,
		ProcessYamlFunctions: true,
	})
}

func executeAtlantisGenerateRepoConfigAffectedOnly(
	outputPath string,
	opts *atlantisGenerationOptions,
	comparison *DescribeAffectedCmdArgs,
) error {
	if comparison.RepoPath != "" && (comparison.Ref != "" || comparison.SHA != "" || comparison.SSHKeyPath != "" || comparison.SSHKeyPassword != "") {
		return fmt.Errorf("%w: if the '--repo-path' flag is specified, the '--ref', '--sha', '--ssh-key' and '--ssh-key-password' flags can't be used", errUtils.ErrAtlantisInvalidFlags)
	}
	affected, err := GetAffectedComponents(comparison)
	if err != nil {
		return err
	}

	opts.affectedProjects = atlantisAffectedProjects(affected)
	return executeAtlantisGenerateRepoConfig(comparison.CLIConfig, outputPath, opts)
}

// Preserve stack/component pairs when intersecting affected deployments with user selectors.
func atlantisAffectedProjects(affected []schema.Affected) map[[2]string]bool {
	projects := make(map[[2]string]bool)
	for i := range affected {
		deployment := &affected[i]
		if deployment.ComponentType == "terraform" {
			projects[[2]string{deployment.Stack, deployment.Component}] = true
		}
	}
	return projects
}

// ExecuteAtlantisGenerateRepoConfig generates repository configuration for Atlantis.
func ExecuteAtlantisGenerateRepoConfig(
	atmosConfig *schema.AtmosConfiguration,
	outputPath string,
	configTemplateNameArg string,
	projectTemplateNameArg string,
	stacks []string,
	components []string,
) error {
	return executeAtlantisGenerateRepoConfig(atmosConfig, outputPath, &atlantisGenerationOptions{
		configTemplate: configTemplateNameArg, projectTemplate: projectTemplateNameArg, stacks: stacks, components: components,
	})
}

func executeAtlantisGenerateRepoConfig(atmosConfig *schema.AtmosConfiguration, outputPath string, opts *atlantisGenerationOptions) error {
	defer perf.Track(atmosConfig, "exec.ExecuteAtlantisGenerateRepoConfig")()
	stacksMap, _, _, err := FindStacksMap(atmosConfig, false)
	if err != nil {
		return err
	}
	if outputPath == "" {
		outputPath = atmosConfig.Integrations.Atlantis.Path
	}
	paths, err := newAtlantisPaths(atmosConfig)
	if err != nil {
		return err
	}
	if err := paths.setOutputPath(outputPath); err != nil {
		return err
	}
	atlantisYaml, err := generateAtlantisProjects(atmosConfig, paths, opts, stacksMap)
	if err != nil {
		return err
	}

	// Explicit paths override the integration setting. Otherwise the CLI writes YAML to stdout.
	if outputPath == "" {
		return u.PrintAsYAML(atmosConfig, atlantisYaml)
	}
	absolute, err := filepath.Abs(outputPath)
	if err != nil {
		return err
	}
	if err := u.EnsureDir(absolute); err != nil {
		return err
	}
	const fileMode = 0o644
	return u.WriteToFileAsYAML(absolute, atlantisYaml, fileMode)
}

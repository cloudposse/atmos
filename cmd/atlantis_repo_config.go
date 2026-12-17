package cmd

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/ci"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
	"github.com/cloudposse/atmos/pkg/ui"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// runAtlantisGenerateRepoConfig executes 'atlantis generate repo-config' command.
func runAtlantisGenerateRepoConfig(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "cmd.runAtlantisGenerateRepoConfig")()

	info, err := e.ProcessCommandLineArgs("", cmd, args, nil)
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
		opts.Templates.Choose = chooseAtlantisTemplate
	}

	affectedOnly, err := flags.GetBool("affected-only")
	if err != nil {
		return err
	}

	if !affectedOnly {
		return executeAtlantisGenerateRepoConfig(&atmosConfig, outputPath, opts)
	}
	comparison, err := atlantisComparisonFromFlags(flags, &atmosConfig)
	if err != nil {
		return err
	}
	return executeAtlantisGenerateRepoConfigAffectedOnly(outputPath, opts, comparison)
}

func atlantisComparisonFromFlags(flags *pflag.FlagSet, config *schema.AtmosConfiguration) (*e.DescribeAffectedCmdArgs, error) {
	comparison := &e.DescribeAffectedCmdArgs{CLIConfig: config, ProcessTemplates: true, ProcessYamlFunctions: true}
	var err error
	if comparison.Ref, err = flags.GetString("ref"); err != nil {
		return nil, err
	}
	if comparison.SHA, err = flags.GetString("sha"); err != nil {
		return nil, err
	}
	if comparison.RepoPath, err = flags.GetString("repo-path"); err != nil {
		return nil, err
	}
	if comparison.SSHKeyPath, err = flags.GetString("ssh-key"); err != nil {
		return nil, err
	}
	if comparison.SSHKeyPassword, err = flags.GetString("ssh-key-password"); err != nil {
		return nil, err
	}
	if comparison.CloneTargetRef, err = flags.GetBool("clone-target-ref"); err != nil {
		return nil, err
	}
	return comparison, nil
}

func atlantisOptionsFromFlags(flags *pflag.FlagSet) (*atlantis.Options, error) {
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
	return &atlantis.Options{
		Templates:  atlantis.TemplateOptions{ConfigTemplate: configTemplateName, ProjectTemplate: projectTemplateName},
		Stacks:     stacks,
		Components: components,
		Selectors:  selectors,
	}, nil
}

func atlantisSelectorsFromFlags(flags *pflag.FlagSet) (tags.Selector, error) {
	const comma = ","
	tagValues, err := flags.GetStringSlice("tags")
	if err != nil {
		return tags.Selector{}, err
	}
	tagSelectors := tags.ParseTagsFlag(strings.Join(tagValues, comma))
	if len(tagSelectors) == 0 && (flags.Changed("tag") || flags.Changed("tags")) {
		return tags.Selector{}, fmt.Errorf("%w: empty --tag/--tags selector, expected at least one tag", errUtils.ErrInvalidFlag)
	}
	labelValues, err := flags.GetStringArray("labels")
	if err != nil {
		return tags.Selector{}, err
	}
	labels, err := tags.ParseLabelsFlagFrom(strings.Join(labelValues, comma), "--label/--labels")
	if err != nil {
		return tags.Selector{}, err
	}
	if len(labels) == 0 && (flags.Changed("label") || flags.Changed("labels")) {
		return tags.Selector{}, fmt.Errorf("%w: empty --label/--labels selector, expected key=value or key:value", errUtils.ErrInvalidFlag)
	}
	return tags.Selector{Tags: tagSelectors, Labels: labels}, nil
}

func executeAtlantisGenerateRepoConfigAffectedOnly(
	outputPath string,
	opts *atlantis.Options,
	comparison *e.DescribeAffectedCmdArgs,
) error {
	if comparison.RepoPath != "" && (comparison.Ref != "" || comparison.SHA != "" || comparison.SSHKeyPath != "" || comparison.SSHKeyPassword != "") {
		return fmt.Errorf("%w: if the '--repo-path' flag is specified, the '--ref', '--sha', '--ssh-key' and '--ssh-key-password' flags can't be used", errUtils.ErrAtlantisInvalidFlags)
	}
	affected, err := e.GetAffectedComponents(comparison)
	if err != nil {
		return err
	}

	opts.AffectedProjects = atlantis.AffectedProjects(affected)
	return executeAtlantisGenerateRepoConfig(comparison.CLIConfig, outputPath, opts)
}

func executeAtlantisGenerateRepoConfig(atmosConfig *schema.AtmosConfiguration, outputPath string, opts *atlantis.Options) error {
	defer perf.Track(atmosConfig, "cmd.ExecuteAtlantisGenerateRepoConfig")()
	stacksMap, _, _, err := e.FindStacksMap(atmosConfig, false)
	if err != nil {
		return err
	}
	if outputPath == "" {
		outputPath = atmosConfig.Integrations.Atlantis.Path
	}
	atlantisYaml, err := atlantis.Generate(atmosConfig, outputPath, opts, stacksMap, e.NamingResolver())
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
	if err := u.WriteToFileAsYAML(absolute, atlantisYaml, fileMode); err != nil {
		return err
	}

	count := len(atlantisYaml.Projects)
	noun := "projects"
	if count == 1 {
		noun = "project"
	}
	ui.Successf("Generated %s with %d %s.", atlantisDisplayPath(outputPath), count, noun)
	return nil
}

// atlantisDisplayPath protects literal filenames from Successf's Markdown renderer.
func atlantisDisplayPath(path string) string {
	if !strings.ContainsAny(path, "\\*_`~[<&") {
		return path
	}
	// Use a delimiter absent from the path and pad it so edge backticks stay literal.
	fence := "`"
	for strings.Contains(path, fence) {
		fence += "`"
	}
	return fence + " " + strings.ReplaceAll(path, "&", "&amp;") + " " + fence
}

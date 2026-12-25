package shared

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"
	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/cobra"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/component/basepath"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

// describeComponentFn is the seam that renders one component's templates for plan path discovery.
var describeComponentFn = e.ExecuteDescribeComponent

// UnregisteredPlanPath means the configured inventory was read and contained no matching root.
type UnregisteredPlanPath struct {
	Path string
}

func (e *UnregisteredPlanPath) Error() string {
	return fmt.Sprintf("%s: no registered Terraform component uses %s", errUtils.ErrComponentNotInStack, e.Path)
}

func (e *UnregisteredPlanPath) Unwrap() error { return errUtils.ErrComponentNotInStack }

// SelectPlanPath finds the named deployments of a physical root before plan hooks run.
// The caller uses the chosen address for both hooks and execution.
func SelectPlanPath(cmd *cobra.Command, info *schema.ConfigAndStacksInfo) (string, string, error) {
	defer perf.Track(nil, "shared.SelectPlanPath")()

	config, err := initCliConfig(*info, true)
	if err != nil {
		return "", "", err
	}
	root, err := os.Stat(info.ComponentFromArg)
	if err != nil {
		return "", "", err
	}
	stacks, err := executeDescribeStacks(&config, info.Stack, nil, []string{"terraform"}, nil, false, false, false, false, nil, nil)
	if err != nil {
		return "", "", err
	}
	targets, err := matchingPlanTargets(&config, stacks, root)
	if err != nil {
		return "", "", err
	}
	commands := slices.Sorted(maps.Keys(targets))
	switch len(commands) {
	case 0:
		return "", "", &UnregisteredPlanPath{Path: info.ComponentFromArg}
	case 1:
		target := targets[commands[0]]
		return target.component, target.stack, nil
	}
	if ci.ModeEnabled(cmd) || !isInteractiveFn() {
		return "", "", errUtils.Build(errUtils.ErrAmbiguousComponentPath).
			WithExplanationf("Several deployments use %s. Choose a component and stack.", info.ComponentFromArg).
			WithExample("```shell\n" + strings.Join(commands, "\n") + "\n```").Err()
	}
	choice, err := selectFromOptions("deployment", "Which deployment should be planned?", commands)
	if err != nil {
		return "", "", err
	}
	target := targets[choice]
	return target.component, target.stack, nil
}

type planTarget struct{ component, stack string }

func matchingPlanTargets(config *schema.AtmosConfiguration, stacks map[string]any, root os.FileInfo) (map[string]planTarget, error) {
	targets := make(map[string]planTarget)
	for stack, raw := range stacks {
		stackData, _ := raw.(map[string]any)
		components, _ := stackData["components"].(map[string]any)
		terraform, _ := components["terraform"].(map[string]any)
		for name, rawEntry := range terraform {
			entry, _ := rawEntry.(map[string]any)
			if !IsComponentDeployable(entry) {
				continue
			}
			entry = resolveTemplatedComponent(config, stack, name, entry)
			path := planSourcePath(config, name, entry, root.IsDir())
			dir, err := os.Stat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("%w: inspect component %s in stack %s: %w", errUtils.ErrStatFile, name, stack, err)
			}
			if os.SameFile(root, dir) {
				command := shellescape.QuoteCommand([]string{"atmos", "terraform", "plan", name, "-s", stack})
				targets[command] = planTarget{name, stack}
			}
		}
	}
	return targets, nil
}

// resolveTemplatedComponent renders the Go templates of a component whose physical `component` value is
// a template, so the folder it names can be matched. Discovery reads raw configuration, so only these
// components are rendered, one at a time, from the stack configuration alone: no template function that
// reads live data runs, no YAML function is evaluated, and no authentication is used. The raw entry is
// returned when rendering fails.
func resolveTemplatedComponent(config *schema.AtmosConfiguration, stack, name string, entry map[string]any) map[string]any {
	physical, _ := entry["component"].(string)
	if !hasTemplate(config, entry, physical) {
		return entry
	}
	resolved, err := describeComponentFn(&e.ExecuteDescribeComponentParams{
		AtmosConfig:         config,
		Component:           name,
		Stack:               stack,
		ComponentType:       "terraform",
		ProcessTemplates:    true,
		AuthDisabled:        true,
		StaticTemplatesOnly: true,
		// Render only the fields that decide the folder and what they reference, so an unrelated
		// value that needs live data cannot prevent the match.
		ErrorOptions: e.DescribeStacksErrorOptions{EvaluationPaths: [][]string{{"component"}}},
	})
	if err != nil {
		log.Debug("Cannot render the templated component for plan path discovery", "component", name, "stack", stack, "error", err)
		return entry
	}
	return resolved
}

// hasTemplate reports whether the value contains the template opener the component renderer uses:
// the component's own `settings.templates.settings.delimiters`, else the one from `atmos.yaml`,
// else `{{`.
func hasTemplate(config *schema.AtmosConfiguration, entry map[string]any, value string) bool {
	var settings schema.Settings
	if raw, ok := entry["settings"].(map[string]any); ok {
		// A settings section that cannot be decoded falls back to the project-wide delimiters.
		_ = mapstructure.Decode(raw, &settings)
	}
	opener := "{{"
	if pair := delimiters.ForComponent(config, &settings); len(pair) == 2 && pair[0] != "" {
		opener = pair[0]
	}
	return strings.Contains(value, opener)
}

func planSourcePath(config *schema.AtmosConfiguration, name string, entry map[string]any, directory bool) string {
	settings, _ := entry["settings"].(map[string]any)
	configuration, _ := settings["configuration"].(map[string]any)
	if configuration["provider"] == "terragrunt" && schema.ConfigurationOwned(settings) {
		source, _ := configuration["source"].(string)
		if source == "" {
			return ""
		}
		if directory {
			source = filepath.Dir(source)
		}
		return filepath.Join(config.BasePathAbsolute, source)
	}
	physical, _ := entry["component"].(string)
	folder := cmp.Or(physical, name)
	// A stack-level `components.terraform.base_path` selects the folder that holds the component.
	if track, err := basepath.FromSection(config, entry); err == nil {
		folder = basepath.Join(track, folder)
	}
	return filepath.Join(config.TerraformDirAbsolutePath, filepath.FromSlash(folder))
}

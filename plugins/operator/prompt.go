package main

import (
	"os"
	"runtime"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/operator"
	"github.com/cloudposse/atmos/pkg/flags/prompt"
)

const (
	planVerb = "plan"
	execVerb = "exec"
)

func previewFlags(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("format") || cmd.Flags().Changed("kind") || cmd.Flags().Changed("summary-file") || cmd.Flags().Changed("service-account")
}

func missingInputs(cmd *cobra.Command, args []string) bool {
	switch cmd.Name() {
	case planVerb:
		return len(args) == 0 || len(args) < 4 && (len(args) > 1 || previewFlags(cmd))
	case execVerb:
		return missingExecInputs(cmd.ArgsLenAtDash(), len(args))
	case "delete", "approve", "suspend", "resume", "reconcile", "shell":
		return len(args) == 0
	default:
		return false
	}
}

func missingExecInputs(dash, count int) bool { return dash == 0 || dash <= 1 && count <= 1 }

type argumentPrompt func(string, []string) (string, error)

func terminalPrompt(title string, options []string) (string, error) {
	return prompt.Value(title, options, func(form *huh.Form) error {
		path := "/dev/tty"
		if runtime.GOOS == "windows" {
			path = "CONOUT$"
		}
		display, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer display.Close()
		return form.WithInput(os.Stdin).WithOutput(display).Run()
	})
}

func completeInputs(cmd *cobra.Command, args []string, c operator.Cluster, ask argumentPrompt) ([]string, error) {
	if cmd.Name() == planVerb {
		preview, err := selectRevisionPlan(cmd, args, ask)
		if err != nil {
			return nil, err
		}
		if preview {
			return revisionInputs(cmd, args, c, ask)
		}
	}
	return targetInputs(cmd, args, c, ask)
}

func targetInputs(cmd *cobra.Command, args []string, c operator.Cluster, ask argumentPrompt) ([]string, error) {
	kind := targetKind(cmd)
	if len(args) == 0 || cmd.Name() == execVerb && cmd.ArgsLenAtDash() == 0 {
		names, err := c.TargetNames(cmd.Context(), kind)
		if err != nil {
			return nil, err
		}
		name, err := ask(kind+" in "+c.Namespace, names)
		if err != nil {
			return nil, err
		}
		args = append([]string{name}, args...)
	}
	if cmd.Name() == execVerb && len(args) == 1 {
		executable, err := ask("Runner executable", nil)
		if err != nil {
			return nil, err
		}
		args = append(args, executable)
	}
	if cmd.Name() == execVerb {
		return args, cobra.MinimumNArgs(2)(cmd, args)
	}
	return args, cobra.ExactArgs(1)(cmd, args)
}

func selectRevisionPlan(cmd *cobra.Command, args []string, ask argumentPrompt) (bool, error) {
	if len(args) > 0 || previewFlags(cmd) {
		return true, nil
	}
	mode, err := ask("Plan operation", []string{"Registered component", "Repository revision"})
	return mode == "Repository revision", err
}

func revisionInputs(cmd *cobra.Command, args []string, c operator.Cluster, ask argumentPrompt) ([]string, error) {
	fields := []string{"AtmosRepository", "Git revision (HEAD or full commit SHA)", "Atmos stack", "Atmos component"}
	for len(args) < len(fields) {
		var options []string
		if len(args) == 0 {
			names, err := c.TargetNames(cmd.Context(), fields[0])
			if err != nil {
				return nil, err
			}
			options = names
		}
		value, err := ask(fields[len(args)], options)
		if err != nil {
			return nil, err
		}
		args = append(args, value)
	}
	return args, planArgs(cmd, args)
}

func targetKind(cmd *cobra.Command) string {
	if stack := cmd.Flags().Lookup("stack"); stack != nil && stack.Value.String() == "true" {
		return "AtmosStack"
	}
	return "AtmosComponent"
}

func canComplete(name string) bool {
	switch name {
	case planVerb, execVerb, "shell", "delete", "suspend", "resume", "approve", "reconcile":
		return true
	}
	return false
}

func targetCompletion(cmd *cobra.Command, args []string, prefix string, c operator.Cluster) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	kinds := []string{targetKind(cmd)}
	if cmd.Name() == planVerb {
		kinds = append(kinds, "AtmosRepository")
		if previewFlags(cmd) {
			kinds = kinds[1:]
		}
	}
	var values []string
	for _, kind := range kinds {
		names, err := c.TargetNames(cmd.Context(), kind)
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		for _, name := range names {
			if strings.HasPrefix(name, prefix) {
				values = append(values, name)
			}
		}
	}
	return values, cobra.ShellCompDirectiveNoFileComp
}

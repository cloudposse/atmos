package internal

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy"
	"github.com/cloudposse/atmos/pkg/policy/admission"
	"github.com/cloudposse/atmos/pkg/policy/guard"
)

// CheckEarlyCommandAdmission covers built-ins before project initialization or
// configuration loading. Custom commands are checked after registration instead.
func CheckEarlyCommandAdmission(root *cobra.Command, args []string) error {
	defer perf.Track(nil, "internal.CheckEarlyCommandAdmission")()
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--help" || arg == "-h" || arg == "--help=true" {
			// Cobra renders help without running argument validators or hooks.
			return nil
		}
	}
	command, _, err := root.Find(args)
	if err != nil || !command.Runnable() {
		return nil
	}
	admission.SetCommandPath(PolicyCommandPath(command))
	return checkCommandAdmission(root, command, args)
}

// installCommandAdmission gates argument validation, before any pre-run hooks.
// Each runnable command is wrapped, so overriding a persistent hook cannot bypass it.
// Restore prevents repeated embedded invocations accumulating wrappers.
func installCommandAdmission(root *cobra.Command) func() {
	var restores []func()
	var visit func(*cobra.Command)
	visit = func(command *cobra.Command) {
		if command.Runnable() {
			originalContext := command.Context()
			restores = append(restores, func() { command.SetContext(originalContext) })
			if command.Args == nil && !command.HasParent() && command.HasSubCommands() {
				// Find uses a nil root Args validator to reject unknown commands
				// before execution and usage rendering. Keep that sentinel intact.
				restores = append(restores, installRootAdmission(command))
			} else {
				original := command.Args
				command.Args = admittedCommandArgs(root, original)
				restores = append(restores, func() { command.Args = original })
			}
		}
		for _, child := range command.Commands() {
			visit(child)
		}
	}
	visit(root)
	return func() {
		for _, restore := range restores {
			restore()
		}
	}
}

// installRootAdmission preserves Cobra's implicit root argument validation while
// gating root execution before its persistent pre-run. Descendants retain their
// own Args gates, including when they override persistent hooks.
func installRootAdmission(root *cobra.Command) func() {
	originalE, original := root.PersistentPreRunE, root.PersistentPreRun
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if cmd == root {
			bindPolicyCommandPath(cmd)
			if err := checkCommandAdmission(root, cmd, args); err != nil {
				return err
			}
		}
		if originalE != nil {
			return originalE(cmd, args)
		}
		if original != nil {
			original(cmd, args)
		}
		return nil
	}
	return func() { root.PersistentPreRunE = originalE }
}

func admittedCommandArgs(root *cobra.Command, original cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		// Cobra drops the pass-through flags it does not own (for example -destroy), and
		// the compatibility translator keeps them aside, so rejoin them for admission.
		if err := checkCommandAdmission(root, cmd, append(slices.Clone(args), compat.GetSeparated()...)); err != nil {
			return err
		}
		bindPolicyCommandPath(cmd)
		if original != nil {
			return original(cmd, args)
		}
		return nil
	}
}

// policyCommandPath returns the canonical command path policies see, without the
// root command name. Native aliases use the canonical path.
func policyCommandPath(root, cmd *cobra.Command) string {
	if canonical := cmd.Annotations["policy-command"]; canonical != "" {
		return canonical
	}
	return strings.TrimPrefix(cmd.CommandPath(), root.Name()+" ")
}

// PolicyCommandPath returns the canonical command path of cmd as policy path fields,
// such as ["secret", "shell"], for inputs that carry a command path.
func PolicyCommandPath(cmd *cobra.Command) []string {
	return strings.Fields(policyCommandPath(cmd.Root(), cmd))
}

// checkCommandAdmission evaluates command policies. The args are only used to derive
// the normalized destroy boolean; their values are never part of the policy input.
func checkCommandAdmission(root, cmd *cobra.Command, args []string) error {
	path := policyCommandPath(root, cmd)
	fields := strings.Fields(path)
	data, err := json.Marshal(policy.CommandInput{CommandPath: fields, Path: fields, Command: path, Destroy: policy.IsDestroyInvocation(fields, args)})
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	return admission.Check(ctx, &policy.Request{Kind: policy.Command, Input: data})
}

// BeginNestedCommandAdmission applies normal command admission and scopes
// credential attribution for a synchronous dispatch that bypasses Cobra.
func BeginNestedCommandAdmission(cmd *cobra.Command, args []string) (func(), error) {
	if err := checkCommandAdmission(cmd.Root(), cmd, args); err != nil {
		return nil, err
	}
	return bindPolicyCommandPath(cmd), nil
}

func bindPolicyCommandPath(cmd *cobra.Command) func() {
	path := PolicyCommandPath(cmd)
	previous := cmd.Context()
	cmd.SetContext(guard.WithCommandPath(previous, path))
	restore := admission.SetCommandPath(path)
	return func() {
		cmd.SetContext(previous)
		restore()
	}
}

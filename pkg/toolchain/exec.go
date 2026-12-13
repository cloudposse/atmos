package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	envpkg "github.com/cloudposse/atmos/pkg/env"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// execFunc is a function variable for executing external commands.
// This allows for testing by replacing with a mock implementation.
// Returns exec.ExitError which preserves the exit code for the caller to handle.
var execFunc = func(binaryPath string, args []string, env []string) error {
	// #nosec G204 -- binaryPath is validated through tool resolution and binary lookup
	cmd := exec.Command(binaryPath, args[1:]...) // args[0] is the binary itself
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Run returns exec.ExitError on non-zero exit, which preserves the exit code.
	// The caller is responsible for extracting the exit code using errors.GetExitCode().
	return cmd.Run()
}

// ToolRunner defines the interface for running and resolving tools (for real and mock installers).
type ToolRunner interface {
	FindBinaryPath(owner, repo, version string, binaryName ...string) (string, error)
	GetResolver() ToolResolver
	CreateLatestFile(owner, repo, version string) error
	ReadLatestFile(owner, repo string) (string, error)
}

// RunExecCommand contains business logic for executing tools.
// It does not depend on cobra.Command, only raw args.
func RunExecCommand(installer ToolRunner, args []string) error {
	return RunExecCommandWithOptions(installer, args, false)
}

// RunExecCommandWithOptions contains business logic for executing tools, with an optional
// dry-run mode. It does not depend on cobra.Command, only raw args.
//
// When dryRun is true, the tool is still resolved and auto-installed if necessary (so the
// dry-run output reflects a real, executable binary path), but execFunc is never invoked —
// the resolved binary path and arguments are printed instead.
func RunExecCommandWithOptions(installer ToolRunner, args []string, dryRun bool) error {
	defer perf.Track(nil, "toolchain.Exec")()

	if len(args) == 0 {
		return fmt.Errorf("%w: no arguments provided. Expected format: tool@version", ErrInvalidToolSpec)
	}

	toolSpec := args[0]
	remainingArgs := args[1:]
	tool, version, err := ParseToolVersionArg(toolSpec)
	if err != nil {
		return err
	}
	if tool == "" {
		return fmt.Errorf("%w: missing tool name", ErrInvalidToolSpec)
	}

	binaryPath, dir, err := resolveExecPath(installer, toolSpec, tool, version)
	if err != nil {
		return err
	}

	execArgs := append([]string{binaryPath}, remainingArgs...)

	if dryRun {
		ui.Writeln(fmt.Sprintf("Would execute: %s", strings.Join(execArgs, " ")))
		return nil
	}

	// Replace the current process with the tool binary.
	env := os.Environ()
	if dir != "" {
		inherited := filepath.SplitList(envpkg.GetPathFromEnvironment(env))
		if !containsPathDir(inherited, dir) {
			marker, _ := os.LookupEnv(ManagedPathEnv)
			env = envpkg.UpdateEnvVar(env, ManagedPathEnv, envpkg.PrependToPath(marker, dir))
		}
		env = envpkg.UpdateEnvironmentPath(env, dir)
	}
	return execFunc(binaryPath, execArgs, env)
}

// ensureToolInstalled checks if the binary exists, otherwise installs it.
// The installer parameter is injected for better testability.
func ensureToolInstalled(_ ToolRunner, tool string) (string, error) {
	binaryPath, err := findBinaryPath(tool)
	if err == nil {
		return binaryPath, nil
	}
	if !errors.Is(err, ErrToolNotFound) && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	if config := GetAtmosConfig(); config != nil && config.Toolchain.EffectiveInstall() == schema.ToolchainInstallNever {
		return "", fmt.Errorf("%w: %s is not installed", ErrToolNotFound, tool)
	}
	ui.Toastf("🔧", "Tool %s is not installed. Installing automatically...", tool)
	// Installing an execution dependency must not change project declarations.
	if installErr := RunAutomaticInstall(tool); installErr != nil {
		return "", fmt.Errorf("failed to auto-install %s: %w",
			tool, installErr)
	}

	return findBinaryPath(tool)
}

func systemExecPath(cfg *schema.AtmosConfiguration, selection *SystemSelection, tool string) (string, string, error) {
	path, err := EnsureSystemDependency(cfg, selection, true)
	if err != nil {
		return "", "", err
	}
	if path == "" {
		return "", "", fmt.Errorf("%w: %s provides no executable; use toolchain packages status", ErrToolNotFound, tool)
	}
	dir, err := SystemBinaryDir(path)
	return path, dir, err
}

func externalExecPath(selection *SystemSelection) (string, string, error) {
	binary, err := selection.PathExecutable()
	if err != nil {
		return "", "", err
	}
	searchPath, _ := os.LookupEnv("PATH")
	dir, err := ExternalBinaryDir(selection.Package, binary, searchPath)
	return binary, dir, err
}

func resolveExecPath(installer ToolRunner, toolSpec, tool, version string) (string, string, error) {
	cfg := GetAtmosConfig()
	external, err := ResolvePathRequest(cfg, tool, version)
	if err != nil {
		return "", "", err
	}
	if external != nil {
		return externalExecPath(external)
	}
	var selection *SystemSelection
	if cfg != nil && cfg.Toolchain.EffectiveInstall() == schema.ToolchainInstallNever {
		selection, err = ResolveInstalledSystem(context.Background(), cfg, tool, version)
	} else {
		selection, err = ResolveSystem(context.Background(), cfg, tool, version, false)
	}
	if err != nil {
		return "", "", err
	}
	if selection != nil {
		return systemExecPath(cfg, selection, tool)
	}
	if _, real := installer.(*Installer); !real {
		if _, _, err := installer.GetResolver().Resolve(tool); err != nil {
			return "", "", fmt.Errorf("invalid tool name: %w", err)
		}
	}
	path, err := ensureToolInstalled(installer, toolSpec)
	return path, filepath.Dir(path), err
}

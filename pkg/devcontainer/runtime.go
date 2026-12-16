package devcontainer

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/container"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

// DetectRuntime detects the container runtime based on settings.
// The ATMOS_CONTAINER_RUNTIME environment variable, when set, overrides the
// devcontainer's `settings.runtime` (environment variables take precedence over
// configuration). Otherwise, if runtimeSetting is specified ("auto", "docker", or
// "podman"), it uses that, and when neither is set it auto-detects the runtime.
func DetectRuntime(runtimeSetting string) (container.Runtime, error) {
	defer perf.Track(nil, "devcontainer.DetectRuntime")()

	ctx := context.Background()

	runtimeSetting, fromEnv := effectiveRuntimeSetting(runtimeSetting)
	if fromEnv {
		log.Debug("Using container runtime from ATMOS_CONTAINER_RUNTIME (overrides devcontainer settings.runtime)", "runtime", runtimeSetting)
	}

	// Config loading promotes the default container.runtime.auto_start setting to
	// the runtime detector, so devcontainers share the same Podman recovery path
	// as container components and workflow steps.
	runtime, err := container.DetectRuntimeWithPreferenceAndRecovery(ctx, runtimeSetting, false)
	if err == nil {
		return runtime, nil
	}

	if runtimeSetting != "" && runtimeSetting != string(container.TypeAuto) && runtimeSetting != string(container.TypeDocker) && runtimeSetting != string(container.TypePodman) {
		source := "Update the devcontainer configuration in `atmos.yaml` to use a valid runtime"
		if fromEnv {
			source = "Set `ATMOS_CONTAINER_RUNTIME` to a valid runtime or unset it (it overrides the devcontainer `settings.runtime`)"
		}
		return nil, errUtils.Build(errUtils.ErrInvalidDevcontainerConfig).
			WithExplanationf("Invalid runtime setting `%s`", runtimeSetting).
			WithHint("Runtime must be `auto`, `docker`, or `podman`").
			WithHint(source).
			WithHint("See Atmos docs: https://atmos.tools/cli/commands/devcontainer/configuration/").
			WithExample(`components:
  devcontainer:
    my-dev:
      settings:
        runtime: auto  # or docker, podman`).
			WithContext("runtime_setting", runtimeSetting).
			WithExitCode(2).
			Err()
	}

	return nil, err
}

// effectiveRuntimeSetting returns the runtime to request, preferring the
// ATMOS_CONTAINER_RUNTIME environment variable over the devcontainer's
// `settings.runtime`. The boolean reports whether the environment won.
func effectiveRuntimeSetting(runtimeSetting string) (string, bool) {
	if envRuntime := container.RuntimeFromEnv(); envRuntime != "" {
		return envRuntime, true
	}
	return runtimeSetting, false
}

// ToCreateConfig converts a devcontainer config to container.CreateConfig.
func ToCreateConfig(config *Config, containerName, devcontainerName, instance string) *container.CreateConfig {
	defer perf.Track(nil, "devcontainer.ToCreateConfig")()

	cwd := getCurrentWorkingDirectory()

	// Expand environment variable values (e.g., ${localEnv:TERM}).
	env := expandContainerEnv(config.ContainerEnv, cwd)

	// Ensure TERM environment variable is set with a sensible default.
	env = ensureTermEnvironment(env)

	createConfig := &container.CreateConfig{
		Name:            containerName,
		Image:           config.Image,
		WorkspaceFolder: config.WorkspaceFolder,
		Env:             env,
		User:            config.RemoteUser,
		Labels:          createDevcontainerLabels(devcontainerName, instance, cwd),
		RunArgs:         config.RunArgs,
		OverrideCommand: config.OverrideCommand,
		Init:            config.Init,
		Privileged:      config.Privileged,
		CapAdd:          config.CapAdd,
		SecurityOpt:     config.SecurityOpt,
	}

	createConfig.Mounts = convertMounts(config, cwd)
	createConfig.Ports = convertPortsWithAttributes(config.ForwardPorts, config.PortsAttributes)

	return createConfig
}

func getCurrentWorkingDirectory() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return cwd
}

func createDevcontainerLabels(devcontainerName, instance, cwd string) map[string]string {
	labels := map[string]string{
		LabelType:                 "devcontainer",
		LabelDevcontainerName:     devcontainerName,
		LabelDevcontainerInstance: instance,
		LabelCreated:              time.Now().Format(time.RFC3339),
	}

	if cwd != "" && cwd != "." {
		labels[LabelWorkspace] = cwd
	}

	return labels
}

func convertMounts(config *Config, cwd string) []container.Mount {
	mounts := make([]container.Mount, 0, len(config.Mounts)+1)

	for _, mountStr := range config.Mounts {
		expandedMountStr := expandDevcontainerVars(mountStr, cwd)
		if mount := parseMountString(expandedMountStr); mount != nil {
			// Skip bind mounts where the source directory doesn't exist.
			if mount.Type == "bind" && mount.Source != "" {
				if _, err := os.Stat(mount.Source); os.IsNotExist(err) {
					log.Warn("Skipping mount for non-existent directory", "source", mount.Source)
					continue
				}
			}
			mounts = append(mounts, *mount)
		}
	}

	if config.WorkspaceMount != "" {
		expandedMountStr := expandDevcontainerVars(config.WorkspaceMount, cwd)
		if mount := parseMountString(expandedMountStr); mount != nil {
			mounts = append(mounts, *mount)
		}
	}

	return mounts
}

func convertPorts(forwardPorts []any) []container.PortBinding {
	return convertPortsWithAttributes(forwardPorts, nil)
}

func convertPortsWithAttributes(forwardPorts []any, attributes map[string]PortAttributes) []container.PortBinding {
	var ports []container.PortBinding
	for _, port := range forwardPorts {
		// JSON includes decode numbers as float64.
		if number, ok := port.(float64); ok {
			port = int(number)
		}
		binding, err := parsePort(port, attributes)
		if err == nil {
			// Dev Container application protocols use TCP Docker bindings.
			if binding.Protocol == "http" || binding.Protocol == "https" {
				binding.Protocol = "tcp"
			}
			ports = append(ports, binding)
		}
	}
	return ports
}

func parsePortNumber(port any) int {
	switch v := port.(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		var portNum int
		_, _ = fmt.Sscanf(v, "%d", &portNum)
		return portNum
	default:
		return 0
	}
}

// parseMountString parses a devcontainer mount string into a container.Mount.
// Format: "type=bind,source=/foo,target=/bar,readonly"
// Returns nil if parsing fails.
func parseMountString(mountStr string) *container.Mount {
	defer perf.Track(nil, "devcontainer.parseMountString")()

	mount := &container.Mount{}
	parts := strings.Split(mountStr, ",")

	for _, part := range parts {
		parseMountPart(part, mount)
	}

	// Validate required fields.
	if mount.Type == "" || mount.Target == "" {
		return nil
	}

	return mount
}

// parseMountPart parses a single part of a mount string and updates the mount.
func parseMountPart(part string, mount *container.Mount) {
	kv := strings.SplitN(part, "=", 2)
	if len(kv) == 1 {
		// Flag without value (like "readonly").
		key := strings.TrimSpace(kv[0])
		if key == "readonly" {
			mount.ReadOnly = true
		}
		return
	}

	key := strings.TrimSpace(kv[0])
	value := strings.TrimSpace(kv[1])

	switch key {
	case "type":
		mount.Type = value
	case "source", "src":
		mount.Source = value
	case "target", "dst", "destination":
		mount.Target = value
	case "readonly", "ro":
		mount.ReadOnly = value == "true" || value == "1"
	}
}

// expandDevcontainerVars expands devcontainer variables in a string.
// Supported variables:
// - ${localWorkspaceFolder} - Current working directory.
// - ${localEnv:VAR} - Environment variable VAR.
func expandDevcontainerVars(s, workspaceFolder string) string {
	defer perf.Track(nil, "devcontainer.expandDevcontainerVars")()

	// Replace ${localWorkspaceFolder}.
	s = strings.ReplaceAll(s, "${localWorkspaceFolder}", workspaceFolder)

	// Replace ${localEnv:VAR} patterns.
	// Find all ${localEnv:VAR} occurrences.
	for {
		start := strings.Index(s, "${localEnv:")
		if start == -1 {
			break
		}

		end := strings.Index(s[start:], "}")
		if end == -1 {
			break
		}
		end += start

		// Extract variable name.
		varName := s[start+len("${localEnv:") : end]
		_ = viper.BindEnv(varName, varName)
		envValue := viper.GetString(varName)

		// Replace the entire ${localEnv:VAR} with the value.
		s = s[:start] + envValue + s[end+1:]
	}

	return s
}

// expandContainerEnv expands devcontainer variables in environment values.
// This allows using ${localEnv:VAR} and ${localWorkspaceFolder} in containerEnv.
func expandContainerEnv(containerEnv map[string]string, cwd string) map[string]string {
	defer perf.Track(nil, "devcontainer.expandContainerEnv")()

	if containerEnv == nil {
		return nil
	}

	expanded := make(map[string]string, len(containerEnv))
	for k, v := range containerEnv {
		expanded[k] = expandDevcontainerVars(v, cwd)
	}

	return expanded
}

// ensureTermEnvironment ensures TERM environment variable is set with a sensible default.
// If TERM is not set in the container environment, it defaults to "xterm-256color".
// This provides a reasonable terminal experience even when the host TERM is not available.
func ensureTermEnvironment(containerEnv map[string]string) map[string]string {
	defer perf.Track(nil, "devcontainer.ensureTermEnvironment")()

	// Create a copy to avoid mutating the original.
	env := make(map[string]string, len(containerEnv)+1)
	for k, v := range containerEnv {
		env[k] = v
	}

	// Check if TERM is already set and has a non-empty value.
	if term, exists := env["TERM"]; !exists || term == "" {
		// Default to xterm-256color for reasonable terminal capabilities.
		env["TERM"] = "xterm-256color"
	}

	return env
}

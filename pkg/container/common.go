package container

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	iolib "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/safenum"
)

// maxBakeEnvCapHint bounds the make() capacity hint for a baked build's
// subprocess environment: a generous upper bound for combined OS env vars
// plus configured bake vars, well beyond any realistic process environment.
const maxBakeEnvCapHint = 1 << 20 // ~1M entries.

// extractContainerID returns the last non-empty line of `create` output.
// Both `docker create` and `podman create` print image-pull progress before the
// container ID when the image is missing locally, so the ID is the final non-empty line.
func extractContainerID(output []byte) string {
	lines := strings.Split(string(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// buildCreateArgs builds the common arguments for container creation.
// This function is shared between Docker and Podman runtimes to avoid duplication.
func buildCreateArgs(config *CreateConfig) []string {
	args := []string{"create", "--name", config.Name, "-it"}

	args = addRuntimeFlags(args, config)
	args = addPullFlag(args, config.PullPolicy)
	args = addNetworkFlags(args, config.Networks)
	args = addHealthAndRestart(args, config)
	args = addMetadata(args, config)
	args = addResourceBindings(args, config)
	args = addImageAndCommand(args, config)

	return args
}

// addPullFlag emits `--pull=never` for the PullNever policy. Docker and Podman
// both pull a missing image during `create` by default, so without the flag a
// `never` policy would still download the image. Other policies emit nothing:
// the caller pulls explicitly for them, and their argument layout is unchanged.
func addPullFlag(args []string, policy string) []string {
	if policy != PullNever {
		return args
	}
	return append(args, "--pull=never")
}

func addNetworkFlags(args []string, networks []NetworkAttachment) []string {
	for _, network := range networks {
		if network.Name == "" {
			continue
		}
		args = append(args, "--network", network.Name)
		for _, alias := range network.Aliases {
			if alias != "" {
				args = append(args, "--network-alias", alias)
			}
		}
	}
	return args
}

// addHealthAndRestart emits the `--restart` and health-check flags. It is a no-op
// when neither is configured, so containers without these settings keep their
// previous argument layout. Shared between Docker and Podman, which accept the
// same `--restart` / `--health-*` / `--no-healthcheck` syntax.
func addHealthAndRestart(args []string, config *CreateConfig) []string {
	args = addRestartFlag(args, config.Restart)
	return addHealthFlags(args, config.HealthCheck)
}

// addRestartFlag emits `--restart=<policy>[:<max_retries>]` (max_retries applies
// only to the `on-failure` policy).
func addRestartFlag(args []string, rp *RestartPolicy) []string {
	if rp == nil || rp.Policy == "" {
		return args
	}
	value := rp.Policy
	if rp.Policy == "on-failure" && rp.MaxRetries > 0 {
		value = fmt.Sprintf("on-failure:%d", rp.MaxRetries)
	}
	return append(args, "--restart", value)
}

// addHealthFlags emits `--no-healthcheck` (when disabled) or the set of
// `--health-*` flags for the configured fields.
func addHealthFlags(args []string, hc *HealthCheck) []string {
	if hc == nil {
		return args
	}
	if hc.Disable {
		return append(args, "--no-healthcheck")
	}
	for _, f := range []struct{ flag, value string }{
		{"--health-cmd", hc.Cmd},
		{"--health-interval", hc.Interval},
		{"--health-timeout", hc.Timeout},
		{"--health-start-period", hc.StartPeriod},
		{"--health-start-interval", hc.StartInterval},
	} {
		if f.value != "" {
			args = append(args, f.flag, f.value)
		}
	}
	if hc.Retries > 0 {
		args = append(args, "--health-retries", strconv.Itoa(hc.Retries))
	}
	return args
}

func addRuntimeFlags(args []string, config *CreateConfig) []string {
	if config.Init {
		args = append(args, "--init")
	}

	if config.Privileged {
		args = append(args, "--privileged")
	}

	for _, cap := range config.CapAdd {
		args = append(args, "--cap-add", cap)
	}

	for _, opt := range config.SecurityOpt {
		args = append(args, "--security-opt", opt)
	}

	return args
}

func addMetadata(args []string, config *CreateConfig) []string {
	for key, value := range config.Labels {
		args = append(args, "--label", fmt.Sprintf(keyValueFormat, key, value))
	}

	for key, value := range config.Env {
		args = append(args, "-e", fmt.Sprintf(keyValueFormat, key, value))
	}

	return args
}

// publishArg returns the `-p` publish value for a port binding. A HostPort of 0
// means "auto-assign": the container engine picks a free host port (read back
// later via inspect). We leave out the host port in that case — passing a literal `0`
// makes Podman reject the spec ("port numbers must be between 1 and 65535").
func publishArg(port PortBinding) string {
	if port.Bind != "" {
		bind := port.Bind
		// IPv6 addresses need brackets to distinguish address colons from ports.
		if strings.Contains(bind, ":") && !strings.HasPrefix(bind, "[") {
			bind = "[" + bind + "]"
		}
		hostPort := ""
		if port.HostPort != 0 {
			hostPort = strconv.Itoa(port.HostPort)
		}
		return fmt.Sprintf("%s:%s:%d/%s", bind, hostPort, port.ContainerPort, port.Protocol)
	}
	if port.HostPort == 0 {
		return fmt.Sprintf("%d/%s", port.ContainerPort, port.Protocol)
	}
	return fmt.Sprintf("%d:%d/%s", port.HostPort, port.ContainerPort, port.Protocol)
}

func addResourceBindings(args []string, config *CreateConfig) []string {
	for _, mount := range config.Mounts {
		mountStr := fmt.Sprintf("type=%s,source=%s,target=%s", mount.Type, mount.Source, mount.Target)
		if mount.ReadOnly {
			mountStr += ",readonly"
		}
		args = append(args, "--mount", mountStr)
	}

	for _, port := range config.Ports {
		args = append(args, "-p", publishArg(port))
	}

	if config.User != "" {
		args = append(args, "--user", config.User)
	}

	if config.WorkspaceFolder != "" {
		args = append(args, "-w", config.WorkspaceFolder)
	}

	return args
}

func addImageAndCommand(args []string, config *CreateConfig) []string {
	args = append(args, config.RunArgs...)

	if config.OverrideCommand {
		// Keep-alive containers run `/bin/sh -c "sleep infinity"` as PID 1, which
		// ignores SIGTERM (the kernel applies no default signal disposition to PID 1).
		// Force the stop signal to SIGKILL so teardown (stop / rm -f) is immediate
		// instead of blocking for the runtime's full stop grace period.
		args = append(args, "--stop-signal", "SIGKILL", "--entrypoint", "/bin/sh")
	}

	args = append(args, config.Image)

	if config.OverrideCommand {
		args = append(args, "-c", "sleep infinity")
	} else {
		// Long-lived service containers run their own command (or the image's
		// default ENTRYPOINT/CMD when none is given).
		args = append(args, config.Command...)
	}

	return args
}

// parseHealth extracts a container's health state from a human-readable status
// string (the `docker ps` / `podman ps` `.Status` form, e.g. "Up 2 hours
// (healthy)" or "Up 3s (health: starting)"). It returns "healthy", "unhealthy",
// "starting", or "" when the container has no health check. Free to call — the
// status string is already fetched during List, so it adds no runtime call.
func parseHealth(status string) string {
	s := strings.ToLower(status)
	switch {
	case strings.Contains(s, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(s, "(healthy)"):
		return "healthy"
	case strings.Contains(s, "health: starting"), strings.Contains(s, "(starting)"):
		return "starting"
	default:
		return ""
	}
}

// normalizeHealth maps a machine-readable health value (the inspect
// `.State.Health.Status` form, e.g. "healthy"/"none") to the canonical Atmos
// health token, returning "" for "none" or anything unrecognized.
func normalizeHealth(health string) string {
	switch strings.ToLower(strings.TrimSpace(health)) {
	case "healthy":
		return "healthy"
	case "unhealthy":
		return "unhealthy"
	case "starting":
		return "starting"
	default:
		return ""
	}
}

// buildExecArgs builds the common arguments for container exec.
// This function is shared between Docker and Podman runtimes to avoid duplication.
func buildExecArgs(containerID string, cmd []string, opts *ExecOptions) []string {
	args := []string{"exec"}

	if opts != nil {
		args = addExecOptions(args, opts)
	}

	args = append(args, containerID)
	args = append(args, cmd...)

	return args
}

func addExecOptions(args []string, opts *ExecOptions) []string {
	if opts.User != "" {
		args = append(args, "--user", opts.User)
	}
	if opts.WorkingDir != "" {
		args = append(args, "-w", opts.WorkingDir)
	}
	if opts.Tty {
		args = append(args, "-t")
	}
	if opts.AttachStdin {
		args = append(args, "-i")
	}
	for _, env := range opts.Env {
		args = append(args, "-e", env)
	}
	return args
}

// buildBuildArgs builds the arguments for a container image build operation.
// This function is shared between Docker and Podman runtimes to avoid duplication.
// Extracted to allow testing the argument building logic without executing commands.
func buildBuildArgs(config *BuildConfig) []string {
	if config.Bake != nil {
		return buildBakeArgs(config)
	}

	args := []string{"build"}
	if config.Engine == "buildx" {
		args = []string{"buildx", "build"}

		if config.Driver != nil {
			args = append(args, "--builder", effectiveDriverName(config.Driver))
		}
		args = appendBuildCacheArgs(args, config.Cache, false)

		args = appendBuildxPublishArgs(args, config)
	}

	if config.NoCache {
		args = append(args, "--no-cache")
	}

	if config.Pull {
		args = append(args, "--pull")
	}

	if config.Target != "" {
		args = append(args, "--target", config.Target)
	}

	// Add build args.
	for key, value := range config.Args {
		args = append(args, "--build-arg", fmt.Sprintf(keyValueFormat, key, value))
	}

	// Add tags.
	for _, tag := range config.Tags {
		args = append(args, "-t", tag)
	}

	// Add context and dockerfile.
	args = append(args, "-f", config.Dockerfile, config.Context)

	return args
}

// appendBuildxPublishArgs appends the Buildx platform, load, and push flags.
func appendBuildxPublishArgs(args []string, config *BuildConfig) []string {
	if len(config.Platforms) > 0 {
		args = append(args, "--platform", strings.Join(config.Platforms, ","))
	}
	if config.Load {
		args = append(args, "--load")
	}
	if config.Push {
		args = append(args, "--push")
	}
	return args
}

func buildBakeArgs(config *BuildConfig) []string {
	args := []string{"buildx", "bake"}

	if config.Driver != nil {
		args = append(args, "--builder", effectiveDriverName(config.Driver))
	}
	args = appendBuildCacheArgs(args, config.Cache, true)

	for _, file := range appendFile(config.Bake.File, config.Bake.Files) {
		args = append(args, "--file", file)
	}

	if config.NoCache {
		args = append(args, "--no-cache")
	}
	if config.Pull {
		args = append(args, "--pull")
	}
	if config.Bake.Load {
		args = append(args, "--load")
	}
	if config.Bake.Push {
		args = append(args, "--push")
	}
	if config.Bake.Print {
		args = append(args, "--print")
	}
	for _, value := range config.Bake.Set {
		args = append(args, "--set", value)
	}

	args = append(args, appendFile(config.Bake.Target, config.Bake.Targets)...)
	return args
}

// bakeVarEnv converts bake variables into sorted "NAME=value" environment entries.
// Docker buildx bake resolves an HCL `variable "NAME" { default = ... }` block from a
// same-named OS environment variable — this has always been supported by every buildx
// release, unlike the `--var` CLI flag, which was added later (buildx PR #3610) and is
// missing from older ships like Debian Trixie's docker-buildx 0.13.1. Keys are sorted so
// callers get deterministic command/environment construction.
func bakeVarEnv(vars map[string]string) []string {
	if len(vars) == 0 {
		return nil
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, fmt.Sprintf(keyValueFormat, k, vars[k]))
	}
	return env
}

// defaultBuilderName is used for the Buildx builder instance when config.Driver.Name is
// unset, so buildx create is idempotent (and its BuildKit cache persists) across separate
// Atmos runs on the same host instead of leaking a freshly-named builder every build.
const defaultBuilderName = "atmos"

// effectiveDriverName returns the configured builder name, falling back to defaultBuilderName.
func effectiveDriverName(driver *DriverConfig) string {
	if driver.Name != "" {
		return driver.Name
	}
	return defaultBuilderName
}

// joinAttrs joins a Buildx cache/driver-opt attribute map into `key=value,key=value` form.
// Keys are sorted for deterministic output.
func joinAttrs(attrs map[string]string) string {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, fmt.Sprintf(keyValueFormat, k, attrs[k]))
	}
	return strings.Join(pairs, ",")
}

func appendFile(first string, rest []string) []string {
	values := make([]string, 0, len(rest))
	if first != "" {
		values = append(values, first)
	}
	values = append(values, rest...)
	return values
}

func buildTagArgs(source, target string) []string {
	return []string{"tag", source, target}
}

func buildPushArgs(image string) []string {
	return []string{"push", image}
}

func buildImageInspectArgs(image string) []string {
	return []string{"image", "inspect", "--format", "{{json .}}", image}
}

// buildRemoveArgs builds the arguments for a container remove operation.
// This function is shared between Docker and Podman runtimes to avoid duplication.
// Extracted to allow testing the argument building logic without executing commands.
func buildRemoveArgs(containerID string, force bool) []string {
	args := []string{"rm"}
	if force {
		args = append(args, "-f")
	}
	args = append(args, containerID)
	return args
}

// buildStopArgs builds the arguments for a container stop operation.
// This function is shared between Docker and Podman runtimes to avoid duplication.
// Extracted to allow testing the argument building logic without executing commands.
func buildStopArgs(containerID string, timeoutSecs int) []string {
	return []string{"stop", "-t", fmt.Sprintf("%d", timeoutSecs), containerID}
}

// buildNetworkConnectArgs builds the arguments for a `network connect` operation,
// attaching containerID to network with each alias registered as a DNS name on
// it. This function is shared between Docker and Podman runtimes to avoid
// duplication. Extracted to allow testing the argument building logic without
// executing commands.
func buildNetworkConnectArgs(network, containerID string, aliases []string) []string {
	args := []string{"network", "connect"}
	for _, alias := range aliases {
		args = append(args, "--alias", alias)
	}
	args = append(args, network, containerID)
	return args
}

// buildLogsArgs builds the arguments for a container logs operation.
// This function is shared between Docker and Podman runtimes to avoid duplication.
// Extracted to allow testing the argument building logic without executing commands.
func buildLogsArgs(containerID string, follow bool, tail string) []string {
	args := []string{"logs"}

	if follow {
		args = append(args, "--follow")
	}

	if tail != "" && tail != "all" {
		args = append(args, "--tail", tail)
	}

	args = append(args, containerID)
	return args
}

// buildShellCommand builds the shell command and exec options for opening an
// interactive shell in a container (via `exec`).
// This function is shared between Docker and Podman runtimes to avoid duplication.
// Extracted to allow testing the command building logic without executing commands.
func buildShellCommand(opts *ShellOptions) ([]string, *ExecOptions) {
	shell := "/bin/bash"
	var shellArgs []string

	if opts != nil {
		if opts.Shell != "" {
			shell = opts.Shell
		}
		if len(opts.ShellArgs) > 0 {
			shellArgs = opts.ShellArgs
		}
	}

	// Build command: shell + args.
	cmd := []string{shell}
	cmd = append(cmd, shellArgs...)

	execOpts := &ExecOptions{
		Tty:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
	}

	if opts != nil {
		if opts.User != "" {
			execOpts.User = opts.User
		}
		// Copy IO streams from ShellOptions to ExecOptions.
		execOpts.Stdin = opts.Stdin
		execOpts.Stdout = opts.Stdout
		execOpts.Stderr = opts.Stderr
	}

	return cmd, execOpts
}

// buildAttachArgs builds the `attach` CLI arguments and exec options for
// attaching to a container's main process (PID 1). Shared between Docker and
// Podman, which accept identical `attach --no-stdin --detach-keys` syntax.
// Extracted to allow testing the argument building logic without executing.
func buildAttachArgs(containerID string, opts *AttachOptions) ([]string, *ExecOptions) {
	args := []string{"attach"}
	execOpts := &ExecOptions{
		Tty:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
	}

	if opts != nil {
		if opts.NoStdin {
			args = append(args, "--no-stdin")
			execOpts.AttachStdin = false
		}
		if opts.DetachKeys != "" {
			args = append(args, "--detach-keys", opts.DetachKeys)
		}
		execOpts.Stdin = opts.Stdin
		execOpts.Stdout = opts.Stdout
		execOpts.Stderr = opts.Stderr
	}

	args = append(args, containerID)
	return args, execOpts
}

// applyCommandEnv sets the environment for a container CLI subprocess.
// When env is non-empty it becomes the command's complete environment (callers
// pass the fully composed environment, which already includes the inherited
// process environment), letting credentials materialized by auth integrations —
// e.g. the DOCKER_CONFIG written by the aws/ecr integration, or AWS_* variables —
// reach the docker/podman CLI. An empty env leaves cmd.Env nil so the command
// inherits os.Environ() unchanged.
func applyCommandEnv(cmd *exec.Cmd, env []string) {
	if len(env) == 0 {
		return
	}
	cmd.Env = env
}

// bakeCommandEnv computes the full subprocess environment for a `docker buildx bake`
// invocation that declares vars, by appending bakeVarEnv entries onto the runtime's base
// env. It returns nil when there's nothing to inject (no Bake, or no Vars), letting the
// caller leave cmd.Env untouched via applyCommandEnv's no-op-on-empty behavior.
//
// Since cmd.Env is a full replacement, not additive (see applyCommandEnv), base is copied
// forward here rather than mutated in place: base is the runtime's shared, reusable env
// field (e.g. DockerRuntime.env), and later commands on the same runtime instance — a
// push or inspect after this build — must not inherit bake vars meant for this one build.
// When base is empty the runtime has no configured env (SetEnv was never called), so
// os.Environ() is used as the starting point instead — matching what an unmodified cmd.Env
// would have inherited anyway.
func bakeCommandEnv(base []string, config *BuildConfig) []string {
	if config.Bake == nil || len(config.Bake.Vars) == 0 {
		return nil
	}
	source := base
	if len(source) == 0 {
		source = os.Environ()
	}
	env := make([]string, 0, safenum.Cap(len(source), len(config.Bake.Vars), maxBakeEnvCapHint))
	env = append(env, source...)
	env = append(env, bakeVarEnv(config.Bake.Vars)...)
	return env
}

// runExecCommand wires IO streams onto an already-built container exec command
// (constructed via the runtime's env-aware command helper) and runs it.
// This function is shared between Docker and Podman runtimes to avoid duplication.
func runExecCommand(execCmd *exec.Cmd, runtimeName string, opts *ExecOptions) error {
	// Setup IO streams with defaults.
	stdin, stdout, stderr := getIOStreams(opts)
	attachIOStreams(execCmd, opts, stdin, stdout, stderr)

	return runCommand(execCmd, runtimeName)
}

// getIOStreams extracts IO streams from opts with fallback defaults.
func getIOStreams(opts *ExecOptions) (io.Reader, io.Writer, io.Writer) {
	var stdin io.Reader = os.Stdin
	stdout := iolib.Data
	stderr := iolib.UI

	if opts != nil {
		if opts.Stdin != nil {
			stdin = opts.Stdin
		}
		if opts.Stdout != nil {
			stdout = opts.Stdout
		}
		if opts.Stderr != nil {
			stderr = opts.Stderr
		}
	}
	return stdin, stdout, stderr
}

// attachIOStreams connects IO streams to command based on opts flags.
func attachIOStreams(cmd *exec.Cmd, opts *ExecOptions, stdin io.Reader, stdout, stderr io.Writer) {
	if opts == nil {
		return
	}
	if opts.AttachStdin {
		cmd.Stdin = stdin
	}
	if opts.AttachStdout {
		cmd.Stdout = stdout
	}
	if opts.AttachStderr {
		cmd.Stderr = stderr
	}
}

// runCommand executes the command and handles error propagation.
func runCommand(cmd *exec.Cmd, runtimeName string) error {
	err := cmd.Run()
	if err == nil {
		return nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		log.Debug("Command exited", "code", exitErr.ExitCode())
		return fmt.Errorf("%w: %s exec exited with code %d: %w", errUtils.ErrContainerRuntimeOperation, runtimeName, exitErr.ExitCode(), err)
	}
	return fmt.Errorf("%w: %s exec failed: %w", errUtils.ErrContainerRuntimeOperation, runtimeName, err)
}

// appendBuildCacheArgs adds cache imports and exports using build or bake syntax.
func appendBuildCacheArgs(args []string, cache *CacheConfig, bake bool) []string {
	if cache == nil {
		return args
	}
	fromFlag, toFlag := "--cache-from", "--cache-to"
	fromPrefix, toPrefix := "", ""
	if bake {
		fromFlag, toFlag = "--set", "--set"
		fromPrefix, toPrefix = "*.cache-from=", "*.cache-to="
	}
	for _, entry := range cache.From {
		args = append(args, fromFlag, fromPrefix+joinAttrs(entry))
	}
	for _, entry := range cache.To {
		args = append(args, toFlag, toPrefix+joinAttrs(entry))
	}
	return args
}

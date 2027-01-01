package atmos

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Blacklisted commands that are never allowed. Every command in the script is checked,
// not only the first word (see validateShellCommand).
var blacklistedCommands = map[string]bool{
	"rm":       true,
	"dd":       true,
	"mkfs":     true,
	"format":   true,
	"fdisk":    true,
	"parted":   true,
	"kill":     true,
	"killall":  true,
	"pkill":    true,
	"reboot":   true,
	"shutdown": true,
	"halt":     true,
	"poweroff": true,
	"init":     true,
}

// ExecuteBashCommandTool executes any shell command.
type ExecuteBashCommandTool struct {
	atmosConfig *schema.AtmosConfiguration
}

// NewExecuteBashCommandTool creates a new bash command execution tool.
func NewExecuteBashCommandTool(atmosConfig *schema.AtmosConfiguration) *ExecuteBashCommandTool {
	return &ExecuteBashCommandTool{
		atmosConfig: atmosConfig,
	}
}

// Name returns the tool name.
func (t *ExecuteBashCommandTool) Name() string {
	return "execute_bash_command"
}

// Description returns the tool description.
func (t *ExecuteBashCommandTool) Description() string {
	return "Execute any shell command and return the output. Use this for git operations, file listing (ls), searching (grep), package management (npm, pip), and other system commands. Examples: 'git status', 'ls -la', 'grep pattern file.txt', 'npm install'. IMPORTANT: Destructive commands (rm, dd, kill, etc.) are blocked for safety."
}

// Parameters returns the tool parameters.
func (t *ExecuteBashCommandTool) Parameters() []tools.Parameter {
	return []tools.Parameter{
		{
			Name:        "command",
			Description: "The shell command to execute. Examples: 'git status', 'ls -la components/', 'grep -r pattern stacks/', 'npm install'. Destructive commands are blocked.",
			Type:        tools.ParamTypeString,
			Required:    true,
		},
		{
			Name:        "working_dir",
			Description: "Optional working directory for command execution. If not specified, uses the Atmos base path. Must be inside the Atmos base path; relative paths are resolved from it.",
			Type:        tools.ParamTypeString,
			Required:    false,
		},
	}
}

// resolveWorkingDir returns the directory to run the command in: the Atmos base path, or
// working_dir resolved against it. The directory must stay inside the base path after
// symlinks are followed.
func (t *ExecuteBashCommandTool) resolveWorkingDir(params map[string]interface{}) (string, error) {
	target, _ := params["working_dir"].(string)
	resolved, ok := resolveWithinBasePath(t.atmosConfig.BasePath, target)
	if !ok {
		return "", fmt.Errorf("%w: %s", errUtils.ErrAIWorkingDirOutsideBasePath, target)
	}
	return resolved, nil
}

// Execute runs the shell command and returns the output.
func (t *ExecuteBashCommandTool) Execute(ctx context.Context, params map[string]interface{}) (*tools.Result, error) {
	command, ok := params["command"].(string)
	if !ok || command == "" {
		return &tools.Result{
			Success: false,
			Error:   fmt.Errorf("%w: command", errUtils.ErrAIToolParameterRequired),
		}, nil
	}

	if strings.TrimSpace(command) == "" {
		return &tools.Result{
			Success: false,
			Error:   errUtils.ErrAICommandEmpty,
		}, nil
	}

	if err := validateShellCommand(command); err != nil {
		log.Warnf("Blocked shell command: %v", err)
		return failedResult(err), nil
	}

	workingDir, err := t.resolveWorkingDir(params)
	if err != nil {
		return failedResult(err), nil
	}

	// The command itself is not logged, because it can hold values such as tokens.
	log.Debugf("Executing shell command in %s", workingDir)

	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = workingDir

	output, err := cmd.CombinedOutput()

	// ProcessState is nil when the command did not start (for example, the working
	// directory does not exist); -1 then says there is no exit code.
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}

	result := &tools.Result{
		Success: err == nil,
		Output:  string(output),
		Data: map[string]interface{}{
			"command":     command,
			"working_dir": workingDir,
			"exit_code":   exitCode,
		},
	}

	if err != nil {
		result.Error = commandError(cmd.ProcessState != nil, exitCode, err)
	}

	return result, nil
}

// commandError describes a command that failed, or that did not start and has no exit code.
func commandError(started bool, exitCode int, err error) error {
	if !started {
		return fmt.Errorf("command did not start: %w", err)
	}
	return fmt.Errorf("command failed with exit code %d: %w", exitCode, err)
}

// failedResult reports a refused or invalid call. Tool errors go in Result.Error; the Go
// error return is kept for failures of the tool itself.
func failedResult(err error) *tools.Result {
	return &tools.Result{Success: false, Error: err}
}

// RequiresPermission returns true if this tool needs permission.
func (t *ExecuteBashCommandTool) RequiresPermission() bool {
	return true // All shell command execution requires user confirmation.
}

// IsRestricted returns true: a shell command can do anything the user can, so it always
// needs confirmation. Callers that cannot ask (the MCP server) refuse it unless it is
// listed in ai.tools.allowed.
func (t *ExecuteBashCommandTool) IsRestricted() bool {
	return true
}

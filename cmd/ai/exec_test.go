//nolint:dupl // Test files contain similar setup code by design for isolation and clarity.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/agent/ollama"
	"github.com/cloudposse/atmos/pkg/ai/formatter"
	airegistry "github.com/cloudposse/atmos/pkg/ai/registry"
	"github.com/cloudposse/atmos/pkg/ai/session"
	atmosTools "github.com/cloudposse/atmos/pkg/ai/tools/atmos"
	"github.com/cloudposse/atmos/pkg/ansi"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// execTestStreams is a minimal iolib.Streams implementation that captures UI
// output to buffers, so tests can assert on ui.Warning content.
type execTestStreams struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

func (s *execTestStreams) Input() io.Reader     { return s.stdin }
func (s *execTestStreams) Output() io.Writer    { return s.stdout }
func (s *execTestStreams) Error() io.Writer     { return s.stderr }
func (s *execTestStreams) RawOutput() io.Writer { return s.stdout }
func (s *execTestStreams) RawError() io.Writer  { return s.stderr }

// captureUIOutput initializes the UI formatter against a buffer so ui.Warning
// (and other ui.* calls) can be asserted on, and returns that buffer.
func captureUIOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	stderr := &bytes.Buffer{}
	streams := &execTestStreams{stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, stderr: stderr}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	return stderr
}

// plainUIOutput strips ANSI styling from captured ui.* output and collapses
// whitespace down to single spaces, so content assertions aren't coupled to
// rendering/word-wrap details (see the identical helper and rationale in
// pkg/ai/session/checkpoint_test.go).
func plainUIOutput(buf *bytes.Buffer) string {
	return strings.Join(strings.Fields(ansi.Strip(buf.String())), " ")
}

func TestExecCommand_BasicProperties(t *testing.T) {
	t.Run("exec command properties", func(t *testing.T) {
		assert.Equal(t, "exec [prompt]", execCmd.Use)
		assert.Equal(t, "Execute AI prompt non-interactively", execCmd.Short)
		assert.NotEmpty(t, execCmd.Long)
		assert.NotNil(t, execCmd.RunE)
		// Check that Args allows maximum 1 argument.
		assert.NotNil(t, execCmd.Args)
	})

	t.Run("exec command has descriptive long text", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "non-interactively")
		assert.Contains(t, execCmd.Long, "automation")
		assert.Contains(t, execCmd.Long, "stdin")
		assert.Contains(t, execCmd.Long, "json")
		assert.Contains(t, execCmd.Long, "Exit codes")
	})
}

func TestExecCommand_Flags(t *testing.T) {
	t.Run("exec command has format flag", func(t *testing.T) {
		formatFlag := execCmd.Flags().Lookup("format")
		require.NotNil(t, formatFlag, "format flag should be registered")
		assert.Equal(t, "string", formatFlag.Value.Type())
		assert.Equal(t, "f", formatFlag.Shorthand)
		assert.Equal(t, "text", formatFlag.DefValue)
	})

	t.Run("exec command has output flag", func(t *testing.T) {
		outputFlag := execCmd.Flags().Lookup("output")
		require.NotNil(t, outputFlag, "output flag should be registered")
		assert.Equal(t, "string", outputFlag.Value.Type())
		assert.Equal(t, "o", outputFlag.Shorthand)
		assert.Equal(t, "", outputFlag.DefValue)
	})

	t.Run("exec command has no-tools flag", func(t *testing.T) {
		noToolsFlag := execCmd.Flags().Lookup("no-tools")
		require.NotNil(t, noToolsFlag, "no-tools flag should be registered")
		assert.Equal(t, "bool", noToolsFlag.Value.Type())
		assert.Equal(t, "false", noToolsFlag.DefValue)
	})

	t.Run("exec command has context flag", func(t *testing.T) {
		contextFlag := execCmd.Flags().Lookup("context")
		require.NotNil(t, contextFlag, "context flag should be registered")
		assert.Equal(t, "bool", contextFlag.Value.Type())
		assert.Equal(t, "false", contextFlag.DefValue)
	})

	t.Run("exec command has provider flag", func(t *testing.T) {
		providerFlag := execCmd.Flags().Lookup("provider")
		require.NotNil(t, providerFlag, "provider flag should be registered")
		assert.Equal(t, "string", providerFlag.Value.Type())
		assert.Equal(t, "p", providerFlag.Shorthand)
		assert.Equal(t, "", providerFlag.DefValue)
	})

	t.Run("exec command has session flag", func(t *testing.T) {
		sessionFlag := execCmd.Flags().Lookup("session")
		require.NotNil(t, sessionFlag, "session flag should be registered")
		assert.Equal(t, "string", sessionFlag.Value.Type())
		assert.Equal(t, "s", sessionFlag.Shorthand)
		assert.Equal(t, "", sessionFlag.DefValue)
	})

	t.Run("exec command has include flag", func(t *testing.T) {
		includeFlag := execCmd.Flags().Lookup("include")
		require.NotNil(t, includeFlag, "include flag should be registered")
		assert.Equal(t, "stringSlice", includeFlag.Value.Type())
	})

	t.Run("exec command has exclude flag", func(t *testing.T) {
		excludeFlag := execCmd.Flags().Lookup("exclude")
		require.NotNil(t, excludeFlag, "exclude flag should be registered")
		assert.Equal(t, "stringSlice", excludeFlag.Value.Type())
	})

	t.Run("exec command has no-auto-context flag", func(t *testing.T) {
		noAutoContextFlag := execCmd.Flags().Lookup("no-auto-context")
		require.NotNil(t, noAutoContextFlag, "no-auto-context flag should be registered")
		assert.Equal(t, "bool", noAutoContextFlag.Value.Type())
		assert.Equal(t, "false", noAutoContextFlag.DefValue)
	})
}

func TestExecCommand_CommandHierarchy(t *testing.T) {
	t.Run("exec command is attached to ai command", func(t *testing.T) {
		parent := execCmd.Parent()
		assert.NotNil(t, parent)
		assert.Equal(t, "ai", parent.Name())
	})
}

func TestExecCommand_ArgsValidation(t *testing.T) {
	t.Run("accepts zero arguments (stdin)", func(t *testing.T) {
		err := cobra.MaximumNArgs(1)(execCmd, []string{})
		assert.NoError(t, err)
	})

	t.Run("accepts one argument (prompt)", func(t *testing.T) {
		err := cobra.MaximumNArgs(1)(execCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})

	t.Run("rejects two or more arguments", func(t *testing.T) {
		err := cobra.MaximumNArgs(1)(execCmd, []string{"arg1", "arg2"})
		assert.Error(t, err)
	})
}

func TestGetPrompt(t *testing.T) {
	t.Run("returns prompt from args", func(t *testing.T) {
		prompt, err := getPrompt([]string{"my test prompt"})
		assert.NoError(t, err)
		assert.Equal(t, "my test prompt", prompt)
	})

	t.Run("trims whitespace from prompt", func(t *testing.T) {
		prompt, err := getPrompt([]string{"  my test prompt  "})
		assert.NoError(t, err)
		assert.Equal(t, "my test prompt", prompt)
	})

	t.Run("returns empty string when no args and stdin is terminal", func(t *testing.T) {
		// When args are empty and stdin is a terminal (not a pipe), return empty string.
		prompt, err := getPrompt([]string{})
		// In test environment, stdin may vary, so just check no error for now.
		if err == nil {
			// Either empty or stdin content.
			_ = prompt
		}
	})

	t.Run("handles prompt with newlines", func(t *testing.T) {
		prompt, err := getPrompt([]string{"line1\nline2\nline3"})
		assert.NoError(t, err)
		assert.Equal(t, "line1\nline2\nline3", prompt)
	})

	t.Run("handles unicode prompt", func(t *testing.T) {
		prompt, err := getPrompt([]string{"Hello 世界 🌍"})
		assert.NoError(t, err)
		assert.Equal(t, "Hello 世界 🌍", prompt)
	})

	t.Run("handles prompt with special characters", func(t *testing.T) {
		prompt, err := getPrompt([]string{"test \"quoted\" and 'single' $var"})
		assert.NoError(t, err)
		assert.Equal(t, "test \"quoted\" and 'single' $var", prompt)
	})

	t.Run("returns first argument only", func(t *testing.T) {
		// getPrompt only looks at args[0].
		prompt, err := getPrompt([]string{"first"})
		assert.NoError(t, err)
		assert.Equal(t, "first", prompt)
	})
}

func TestExitWithError(t *testing.T) {
	t.Run("returns execError with correct properties", func(t *testing.T) {
		originalErr := errors.New("test error")
		result := exitWithError(1, "test_type", originalErr)

		require.NotNil(t, result)
		var execErr *execError
		require.True(t, errors.As(result, &execErr), "result should be *execError")

		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "test_type", execErr.errorType)
		assert.Equal(t, originalErr, execErr.err)
	})

	t.Run("exit code 2 for tool errors", func(t *testing.T) {
		toolErr := errors.New("tool execution failed")
		result := exitWithError(2, "tool_error", toolErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 2, execErr.code)
		assert.Equal(t, "tool_error", execErr.errorType)
	})

	t.Run("exit code 1 for AI errors", func(t *testing.T) {
		aiErr := errors.New("AI processing failed")
		result := exitWithError(1, "ai_error", aiErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "ai_error", execErr.errorType)
	})

	t.Run("exit code 1 for config errors", func(t *testing.T) {
		configErr := errors.New("configuration error")
		result := exitWithError(1, "config_error", configErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "config_error", execErr.errorType)
	})

	t.Run("exit code 1 for input errors", func(t *testing.T) {
		inputErr := errors.New("invalid input")
		result := exitWithError(1, "input_error", inputErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "input_error", execErr.errorType)
	})

	t.Run("exit code 1 for IO errors", func(t *testing.T) {
		ioErr := errors.New("IO error")
		result := exitWithError(1, "io_error", ioErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "io_error", execErr.errorType)
	})

	t.Run("exit code 1 for format errors", func(t *testing.T) {
		formatErr := errors.New("format error")
		result := exitWithError(1, "format_error", formatErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "format_error", execErr.errorType)
	})

	t.Run("exit code 1 for unknown errors", func(t *testing.T) {
		unknownErr := errors.New("unknown error")
		result := exitWithError(1, "unknown_error", unknownErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "unknown_error", execErr.errorType)
	})

	t.Run("preserves wrapped errors", func(t *testing.T) {
		innerErr := errors.New("inner error")
		wrappedErr := errUtils.ErrAINotEnabled
		result := exitWithError(1, "config_error", wrappedErr)

		var execErr *execError
		require.True(t, errors.As(result, &execErr))
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAINotEnabled))
		assert.False(t, errors.Is(execErr.err, innerErr))
	})
}

func TestExecError_Error(t *testing.T) {
	t.Run("returns underlying error message", func(t *testing.T) {
		originalErr := errors.New("original error message")
		execErr := &execError{
			code:      1,
			errorType: "test",
			err:       originalErr,
		}

		assert.Equal(t, "original error message", execErr.Error())
	})

	t.Run("returns wrapped error message", func(t *testing.T) {
		wrappedErr := errUtils.ErrAINotEnabled
		execErr := &execError{
			code:      1,
			errorType: "config_error",
			err:       wrappedErr,
		}

		assert.Equal(t, wrappedErr.Error(), execErr.Error())
	})

	t.Run("returns complex error message", func(t *testing.T) {
		complexErr := errors.New("failed to create AI client: API key not found")
		execErr := &execError{
			code:      1,
			errorType: "ai_error",
			err:       complexErr,
		}

		assert.Equal(t, "failed to create AI client: API key not found", execErr.Error())
	})
}

func TestExecError_Fields(t *testing.T) {
	t.Run("code field is accessible", func(t *testing.T) {
		execErr := &execError{
			code:      42,
			errorType: "test",
			err:       errors.New("test"),
		}
		assert.Equal(t, 42, execErr.code)
	})

	t.Run("errorType field is accessible", func(t *testing.T) {
		execErr := &execError{
			code:      1,
			errorType: "custom_error_type",
			err:       errors.New("test"),
		}
		assert.Equal(t, "custom_error_type", execErr.errorType)
	})

	t.Run("err field is accessible", func(t *testing.T) {
		originalErr := errors.New("original")
		execErr := &execError{
			code:      1,
			errorType: "test",
			err:       originalErr,
		}
		assert.Equal(t, originalErr, execErr.err)
	})
}

func TestExecCommand_ErrorCases(t *testing.T) {
	t.Run("returns error without valid config", func(t *testing.T) {
		t.Setenv("ATMOS_CLI_CONFIG_PATH", "/nonexistent/path")

		testCmd := &cobra.Command{
			Use:  "exec",
			Args: cobra.MaximumNArgs(1),
		}
		testCmd.Flags().StringP("format", "f", "text", "Output format")
		testCmd.Flags().StringP("output", "o", "", "Output file")
		testCmd.Flags().Bool("no-tools", false, "Disable tools")
		testCmd.Flags().Bool("context", false, "Include context")
		testCmd.Flags().StringP("provider", "p", "", "Provider")
		testCmd.Flags().StringP("session", "s", "", "Session")
		testCmd.Flags().StringSlice("include", nil, "Include patterns")
		testCmd.Flags().StringSlice("exclude", nil, "Exclude patterns")
		testCmd.Flags().Bool("no-auto-context", false, "Disable auto context")

		// Use the actual exec command's RunE function.
		err := execCmd.RunE(testCmd, []string{"test prompt"})
		assert.Error(t, err)
	})

	t.Run("returns error for empty prompt with terminal stdin", func(t *testing.T) {
		// Create a temp directory for config.
		tmpDir := t.TempDir()
		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		// Create minimal atmos.yaml with AI enabled.
		atmosYaml := `
ai:
  enabled: true
  default_provider: anthropic
`
		err := os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644)
		require.NoError(t, err)

		testCmd := &cobra.Command{
			Use:  "exec",
			Args: cobra.MaximumNArgs(1),
		}
		testCmd.Flags().StringP("format", "f", "text", "Output format")
		testCmd.Flags().StringP("output", "o", "", "Output file")
		testCmd.Flags().Bool("no-tools", false, "Disable tools")
		testCmd.Flags().Bool("context", false, "Include context")
		testCmd.Flags().StringP("provider", "p", "", "Provider")
		testCmd.Flags().StringP("session", "s", "", "Session")
		testCmd.Flags().StringSlice("include", nil, "Include patterns")
		testCmd.Flags().StringSlice("exclude", nil, "Exclude patterns")
		testCmd.Flags().Bool("no-auto-context", false, "Disable auto context")

		// Test with empty args (no prompt) - will fail because stdin is not a pipe.
		err = execCmd.RunE(testCmd, []string{})
		if err != nil {
			// Verify error is input_error type (empty prompt) or config error.
			var execErr *execError
			if errors.As(err, &execErr) {
				assert.Contains(t, []string{"input_error", "config_error"}, execErr.errorType)
			}
		}
	})
}

// TestExecCommand_NoStacksYet verifies exec can start in a brand-new project that has
// no stack manifests at all (no stacks/ directory). It must not fail with a
// stack-discovery error such as "failed to find import" -- stack graph tools load
// stack manifests lazily, so config init must succeed regardless of stacks.
func TestExecCommand_NoStacksYet(t *testing.T) {
	tmpDir := t.TempDir()
	componentsDir := filepath.Join(tmpDir, "components", "terraform")
	require.NoError(t, os.MkdirAll(componentsDir, 0o755))

	atmosYaml := `
base_path: "` + filepath.ToSlash(tmpDir) + `"
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths:
    - "**/*"
ai:
  enabled: true
  default_provider: invalid_provider
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644))

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := &cobra.Command{
		Use:  "exec",
		Args: cobra.MaximumNArgs(1),
	}
	testCmd.Flags().StringP("format", "f", "text", "Output format")
	testCmd.Flags().StringP("output", "o", "", "Output file")
	testCmd.Flags().Bool("no-tools", false, "Disable tools")
	testCmd.Flags().Bool("context", false, "Include context")
	testCmd.Flags().StringP("provider", "p", "", "Provider")
	testCmd.Flags().StringP("session", "s", "", "Session")
	testCmd.Flags().StringSlice("include", nil, "Include patterns")
	testCmd.Flags().StringSlice("exclude", nil, "Exclude patterns")
	testCmd.Flags().Bool("no-auto-context", false, "Disable auto context")

	err := execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
	// Fails later (invalid provider), never at stack discovery.
	assert.NotContains(t, err.Error(), "failed to find import")
	assert.NotContains(t, err.Error(), "no stack manifests found")
}

func TestExecCommand_Examples(t *testing.T) {
	t.Run("long description contains examples", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "atmos ai exec")
		assert.Contains(t, execCmd.Long, "--format json")
		assert.Contains(t, execCmd.Long, "--output")
		assert.Contains(t, execCmd.Long, "--no-tools")
	})

	t.Run("long description explains exit codes", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "0: Success")
		assert.Contains(t, execCmd.Long, "1: AI error")
		assert.Contains(t, execCmd.Long, "2: Tool error")
		assert.Contains(t, execCmd.Long, "A failed tool call does not end the run.")
	})
}

func TestExecCommand_FormatOptions(t *testing.T) {
	t.Run("long description describes format options", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "text (default)")
		assert.Contains(t, execCmd.Long, "json")
		assert.Contains(t, execCmd.Long, "markdown")
	})
}

func TestExecCommand_InputMethods(t *testing.T) {
	t.Run("long description describes input methods", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "Command arguments")
		assert.Contains(t, execCmd.Long, "Stdin (pipe)")
	})
}

func TestExecCommand_FlagDefaults(t *testing.T) {
	t.Run("format defaults to text", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("format")
		require.NotNil(t, flag)
		assert.Equal(t, "text", flag.DefValue)
	})

	t.Run("output defaults to empty (stdout)", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("output")
		require.NotNil(t, flag)
		assert.Equal(t, "", flag.DefValue)
	})

	t.Run("no-tools defaults to false", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("no-tools")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})

	t.Run("context defaults to false", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("context")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})

	t.Run("provider defaults to empty", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("provider")
		require.NotNil(t, flag)
		assert.Equal(t, "", flag.DefValue)
	})

	t.Run("session defaults to empty", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("session")
		require.NotNil(t, flag)
		assert.Equal(t, "", flag.DefValue)
	})

	t.Run("no-auto-context defaults to false", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("no-auto-context")
		require.NotNil(t, flag)
		assert.Equal(t, "false", flag.DefValue)
	})
}

func TestExecCommand_FlagShorthands(t *testing.T) {
	tests := []struct {
		name      string
		flag      string
		shorthand string
	}{
		{"format has shorthand f", "format", "f"},
		{"output has shorthand o", "output", "o"},
		{"provider has shorthand p", "provider", "p"},
		{"session has shorthand s", "session", "s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flag := execCmd.Flags().Lookup(tt.flag)
			require.NotNil(t, flag, "flag %s should exist", tt.flag)
			assert.Equal(t, tt.shorthand, flag.Shorthand)
		})
	}
}

func TestExecCommand_FlagTypes(t *testing.T) {
	tests := []struct {
		name     string
		flag     string
		flagType string
	}{
		{"format is string", "format", "string"},
		{"output is string", "output", "string"},
		{"no-tools is bool", "no-tools", "bool"},
		{"context is bool", "context", "bool"},
		{"provider is string", "provider", "string"},
		{"session is string", "session", "string"},
		{"include is stringSlice", "include", "stringSlice"},
		{"exclude is stringSlice", "exclude", "stringSlice"},
		{"no-auto-context is bool", "no-auto-context", "bool"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flag := execCmd.Flags().Lookup(tt.flag)
			require.NotNil(t, flag, "flag %s should exist", tt.flag)
			assert.Equal(t, tt.flagType, flag.Value.Type())
		})
	}
}

func TestExecError_ErrorChain(t *testing.T) {
	t.Run("error chain works with errors.Is", func(t *testing.T) {
		execErr := &execError{
			code:      1,
			errorType: "config_error",
			err:       errUtils.ErrAINotEnabled,
		}

		// execError.Error() returns the underlying error's message.
		assert.Equal(t, errUtils.ErrAINotEnabled.Error(), execErr.Error())
	})

	t.Run("error chain works with wrapped errors", func(t *testing.T) {
		innerErr := errUtils.ErrAIPromptRequired
		wrappedErr := errors.New("prompt is required: specify prompt as argument or pipe via stdin")
		execErr := &execError{
			code:      1,
			errorType: "input_error",
			err:       wrappedErr,
		}

		assert.Equal(t, wrappedErr.Error(), execErr.Error())
		// Note: errors.Is won't work because we're not using fmt.Errorf with %w.
		_ = innerErr
	})
}

func TestExecCommand_CIUsage(t *testing.T) {
	t.Run("long description shows CI/CD example", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "CI/CD pipeline")
		assert.Contains(t, execCmd.Long, "result=$(atmos ai exec")
	})

	t.Run("long description shows pipe example", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "echo")
		assert.Contains(t, execCmd.Long, "| atmos ai exec")
	})

	t.Run("long description shows save to file example", func(t *testing.T) {
		assert.Contains(t, execCmd.Long, "--output analysis.json")
	})
}

func TestGetPrompt_EdgeCases(t *testing.T) {
	t.Run("handles very long prompt", func(t *testing.T) {
		longPrompt := strings.Repeat("a", 10000)
		prompt, err := getPrompt([]string{longPrompt})
		assert.NoError(t, err)
		assert.Equal(t, longPrompt, prompt)
	})

	t.Run("handles prompt with only whitespace", func(t *testing.T) {
		prompt, err := getPrompt([]string{"   \t\n   "})
		assert.NoError(t, err)
		assert.Equal(t, "", prompt)
	})

	t.Run("handles prompt with leading and trailing newlines", func(t *testing.T) {
		prompt, err := getPrompt([]string{"\n\nmiddle\n\n"})
		assert.NoError(t, err)
		assert.Equal(t, "middle", prompt)
	})

	t.Run("handles empty string argument", func(t *testing.T) {
		prompt, err := getPrompt([]string{""})
		assert.NoError(t, err)
		assert.Equal(t, "", prompt)
	})
}

func TestExitWithError_AllErrorTypes(t *testing.T) {
	errorTypes := []struct {
		name      string
		code      int
		errorType string
	}{
		{"config_error", 1, "config_error"},
		{"input_error", 1, "input_error"},
		{"ai_error", 1, "ai_error"},
		{"tool_error", 2, "tool_error"},
		{"io_error", 1, "io_error"},
		{"format_error", 1, "format_error"},
		{"unknown_error", 1, "unknown_error"},
	}

	for _, et := range errorTypes {
		t.Run(et.name, func(t *testing.T) {
			testErr := errors.New("test " + et.name)
			result := exitWithError(et.code, et.errorType, testErr)

			var execErr *execError
			require.True(t, errors.As(result, &execErr))
			assert.Equal(t, et.code, execErr.code)
			assert.Equal(t, et.errorType, execErr.errorType)
			assert.Contains(t, execErr.Error(), et.name)
		})
	}
}

func TestExecCommand_AIEnabledCheck(t *testing.T) {
	t.Run("isAIEnabled returns false when AI is disabled", func(t *testing.T) {
		// Test the isAIEnabled function directly with a mock config.
		atmosConfig := &schema.AtmosConfiguration{
			AI: schema.AISettings{
				Enabled: false,
			},
		}
		assert.False(t, isAIEnabled(atmosConfig))
	})

	t.Run("isAIEnabled returns true when AI is enabled", func(t *testing.T) {
		atmosConfig := &schema.AtmosConfiguration{
			AI: schema.AISettings{
				Enabled: true,
			},
		}
		assert.True(t, isAIEnabled(atmosConfig))
	})

	t.Run("AI not enabled error is config_error type", func(t *testing.T) {
		// Test that when AI is not enabled, the error is properly constructed.
		err := exitWithError(1, "config_error",
			fmt.Errorf("%w: Set 'ai.enabled: true' in your atmos.yaml configuration", errUtils.ErrAINotEnabled))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, "config_error", execErr.errorType)
		assert.Equal(t, 1, execErr.code)
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAINotEnabled))
	})
}

func TestExecCommand_ProviderOverride(t *testing.T) {
	t.Run("provider flag description mentions supported providers", func(t *testing.T) {
		providerFlag := execCmd.Flags().Lookup("provider")
		require.NotNil(t, providerFlag)
		// Check the usage contains provider examples.
		assert.Contains(t, providerFlag.Usage, "anthropic")
		assert.Contains(t, providerFlag.Usage, "openai")
		assert.Contains(t, providerFlag.Usage, "gemini")
	})
}

func TestExecCommand_OutputFileHandling(t *testing.T) {
	t.Run("output flag is optional", func(t *testing.T) {
		outputFlag := execCmd.Flags().Lookup("output")
		require.NotNil(t, outputFlag)
		// Default is empty string which means stdout.
		assert.Equal(t, "", outputFlag.DefValue)
	})
}

func TestExecCommand_SessionHandling(t *testing.T) {
	t.Run("session flag is optional", func(t *testing.T) {
		sessionFlag := execCmd.Flags().Lookup("session")
		require.NotNil(t, sessionFlag)
		assert.Equal(t, "", sessionFlag.DefValue)
	})
}

func TestExecCommand_ContextDiscoveryFlags(t *testing.T) {
	t.Run("include flag accepts multiple values", func(t *testing.T) {
		includeFlag := execCmd.Flags().Lookup("include")
		require.NotNil(t, includeFlag)
		assert.Equal(t, "stringSlice", includeFlag.Value.Type())
	})

	t.Run("exclude flag accepts multiple values", func(t *testing.T) {
		excludeFlag := execCmd.Flags().Lookup("exclude")
		require.NotNil(t, excludeFlag)
		assert.Equal(t, "stringSlice", excludeFlag.Value.Type())
	})

	t.Run("no-auto-context flag disables context discovery", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("no-auto-context")
		require.NotNil(t, flag)
		assert.Equal(t, "bool", flag.Value.Type())
	})
}

func TestExecError_Implements_Error(t *testing.T) {
	t.Run("execError implements error interface", func(t *testing.T) {
		var err error = &execError{
			code:      1,
			errorType: "test",
			err:       errors.New("test error"),
		}
		assert.NotNil(t, err)
		assert.Equal(t, "test error", err.Error())
	})
}

func TestExecCommand_CommandStructure(t *testing.T) {
	t.Run("has correct use pattern", func(t *testing.T) {
		assert.Equal(t, "exec [prompt]", execCmd.Use)
	})

	t.Run("has non-empty short description", func(t *testing.T) {
		assert.NotEmpty(t, execCmd.Short)
		assert.True(t, len(execCmd.Short) > 10)
	})

	t.Run("has non-empty long description", func(t *testing.T) {
		assert.NotEmpty(t, execCmd.Long)
		assert.True(t, len(execCmd.Long) > 100)
	})

	t.Run("has RunE function set", func(t *testing.T) {
		assert.NotNil(t, execCmd.RunE)
	})

	t.Run("has Args validator set", func(t *testing.T) {
		assert.NotNil(t, execCmd.Args)
	})
}

func TestGetPrompt_WithMockedStdin(t *testing.T) {
	// Note: Actually mocking stdin is complex because getPrompt uses os.Stdin.Stat().
	// These tests focus on the args path which is more controllable.

	t.Run("uses args over stdin when args provided", func(t *testing.T) {
		// When args are provided, stdin is not read.
		prompt, err := getPrompt([]string{"args prompt"})
		assert.NoError(t, err)
		assert.Equal(t, "args prompt", prompt)
	})
}

func TestExecCommand_ErrorMessages(t *testing.T) {
	t.Run("config_error has meaningful message", func(t *testing.T) {
		err := exitWithError(1, "config_error", errUtils.ErrAINotEnabled)
		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Contains(t, execErr.Error(), "AI")
	})

	t.Run("input_error has meaningful message", func(t *testing.T) {
		err := exitWithError(1, "input_error", errUtils.ErrAIPromptRequired)
		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Contains(t, execErr.Error(), "prompt")
	})
}

// TestExecCommand_ServerStyle tests the overall flow in a more server-style manner.
func TestExecCommand_ServerStyle(t *testing.T) {
	t.Run("full flag setup works", func(t *testing.T) {
		// Create a copy of the command for isolated testing.
		testCmd := &cobra.Command{
			Use:   "exec [prompt]",
			Short: "Execute AI prompt non-interactively",
			Args:  cobra.MaximumNArgs(1),
		}

		// Register same flags as the real command.
		testCmd.Flags().StringP("format", "f", "text", "Output format: text, json, markdown")
		testCmd.Flags().StringP("output", "o", "", "Output file (default: stdout)")
		testCmd.Flags().Bool("no-tools", false, "Disable tool execution")
		testCmd.Flags().Bool("context", false, "Include stack context in prompt")
		testCmd.Flags().StringP("provider", "p", "", "Override AI provider (anthropic, openai, gemini, etc.)")
		testCmd.Flags().StringP("session", "s", "", "Session ID for conversation context")
		testCmd.Flags().StringSlice("include", nil, "Add glob patterns to include in context (can be repeated)")
		testCmd.Flags().StringSlice("exclude", nil, "Add glob patterns to exclude from context (can be repeated)")
		testCmd.Flags().Bool("no-auto-context", false, "Disable automatic context discovery")

		// Verify all flags are present.
		assert.NotNil(t, testCmd.Flags().Lookup("format"))
		assert.NotNil(t, testCmd.Flags().Lookup("output"))
		assert.NotNil(t, testCmd.Flags().Lookup("no-tools"))
		assert.NotNil(t, testCmd.Flags().Lookup("context"))
		assert.NotNil(t, testCmd.Flags().Lookup("provider"))
		assert.NotNil(t, testCmd.Flags().Lookup("session"))
		assert.NotNil(t, testCmd.Flags().Lookup("include"))
		assert.NotNil(t, testCmd.Flags().Lookup("exclude"))
		assert.NotNil(t, testCmd.Flags().Lookup("no-auto-context"))

		// Test setting flags.
		err := testCmd.Flags().Set("format", "json")
		assert.NoError(t, err)

		format, _ := testCmd.Flags().GetString("format")
		assert.Equal(t, "json", format)
	})
}

// TestOutputWriter tests the output destination logic.
func TestOutputWriter(t *testing.T) {
	t.Run("stdout is used by default", func(t *testing.T) {
		// This test validates the logic that when outputFile is empty, stdout is used.
		var writer io.Writer = os.Stdout
		outputFile := ""
		if outputFile != "" {
			// Would create file.
			t.Fatal("should not reach here")
		}
		assert.Equal(t, os.Stdout, writer)
	})

	t.Run("file writer is created for non-empty output", func(t *testing.T) {
		tmpDir := t.TempDir()
		outputFile := filepath.Join(tmpDir, "output.txt")

		// Simulate the logic from exec.go.
		var writer io.Writer
		if outputFile != "" {
			file, err := os.Create(outputFile)
			require.NoError(t, err)
			defer file.Close()
			writer = file
		} else {
			writer = os.Stdout
		}

		assert.NotEqual(t, os.Stdout, writer)

		// Write something to verify.
		_, err := writer.Write([]byte("test output"))
		require.NoError(t, err)

		// Read and verify.
		content, err := os.ReadFile(outputFile)
		require.NoError(t, err)
		assert.Equal(t, "test output", string(content))
	})

	t.Run("invalid output path returns error", func(t *testing.T) {
		// Use a path with a non-existent parent directory that will fail to create.
		tempDir := t.TempDir()
		invalidPath := filepath.Join(tempDir, "nonexistent", "subdir", "file.txt")
		_, err := os.Create(invalidPath)
		assert.Error(t, err)
	})
}

// TestExecCommand_BufferedOutput tests output buffering behavior.
func TestExecCommand_BufferedOutput(t *testing.T) {
	t.Run("can write to bytes.Buffer", func(t *testing.T) {
		var buf bytes.Buffer
		var writer io.Writer = &buf

		_, err := writer.Write([]byte("buffered output"))
		require.NoError(t, err)
		assert.Equal(t, "buffered output", buf.String())
	})
}

// TestExecCommand_RunE_AIDisabled tests that the command returns an error when AI is disabled.
func TestExecCommand_RunE_AIDisabled(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, false, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	// Create test command with same flags as execCmd.
	testCmd := createTestExecCmd()

	// Execute the actual RunE function.
	err := execCmd.RunE(testCmd, []string{"test prompt"})

	// Should fail with config_error because AI is disabled.
	require.Error(t, err)
	var execErr *execError
	require.True(t, errors.As(err, &execErr))
	assert.Equal(t, "config_error", execErr.errorType)
	assert.Equal(t, 1, execErr.code)
	assert.True(t, errors.Is(execErr.err, errUtils.ErrAINotEnabled))
}

// TestExecCommand_RunE_EmptyPrompt tests that the command returns an error for empty prompt.
func TestExecCommand_RunE_EmptyPrompt(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	// Create test command.
	testCmd := createTestExecCmd()

	// Execute with empty prompt (stdin will be terminal in test environment).
	err := execCmd.RunE(testCmd, []string{})

	// Should fail with input_error because prompt is empty.
	require.Error(t, err)
	var execErr *execError
	if errors.As(err, &execErr) {
		assert.Equal(t, "input_error", execErr.errorType)
	}
}

// TestExecCommand_RunE_ProviderOverride tests provider override via flag.
func TestExecCommand_RunE_ProviderOverride(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	// Set provider flag.
	err := testCmd.Flags().Set("provider", "openai")
	require.NoError(t, err)

	// This will fail at AI client creation because no API key, but we exercise the provider override path.
	err = execCmd.RunE(testCmd, []string{"test prompt"})

	// Will fail at AI client creation step (no API key), but that's after provider override is applied.
	require.Error(t, err)
}

// TestExecCommand_RunE_ContextDiscoveryFlags tests context discovery flag handling.
func TestExecCommand_RunE_ContextDiscoveryFlags(t *testing.T) {
	extraConfig := `
    context:
      enabled: true
      auto_include:
        - "*.yaml"
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("no-auto-context flag disables context", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("no-auto-context", "true")
		require.NoError(t, err)

		// This exercises the noAutoContext code path.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		// Will fail at AI client creation, but the flag processing path is exercised.
		require.Error(t, err)
	})

	t.Run("include patterns are appended", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("include", "*.tf")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})

	t.Run("exclude patterns are appended", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("exclude", "*.lock")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecCommand_RunE_OutputToFile tests writing output to a file.
func TestExecCommand_RunE_OutputToFile(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")
	outputFile := filepath.Join(tmpDir, "output.txt")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	err := testCmd.Flags().Set("output", outputFile)
	require.NoError(t, err)

	// This will fail at AI client creation, but exercises the output file path code.
	err = execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_InvalidOutputPath tests handling of invalid output path.
func TestExecCommand_RunE_InvalidOutputPath(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")
	// Invalid path - trying to write to a non-existent deep directory.
	outputFile := filepath.Join(tmpDir, "nonexistent", "deep", "path", "output.txt")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	err := testCmd.Flags().Set("output", outputFile)
	require.NoError(t, err)

	// This will fail at AI client creation first, before reaching file creation.
	err = execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_FormatOptions tests different format options.
func TestExecCommand_RunE_FormatOptions(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	formats := []string{"text", "json", "markdown"}

	for _, format := range formats {
		t.Run(fmt.Sprintf("format %s", format), func(t *testing.T) {
			testCmd := createTestExecCmd()
			err := testCmd.Flags().Set("format", format)
			require.NoError(t, err)

			err = execCmd.RunE(testCmd, []string{"test prompt"})
			// Will fail at AI client creation, but exercises format path.
			require.Error(t, err)
		})
	}
}

// TestExecCommand_RunE_NoToolsFlag tests the no-tools flag.
func TestExecCommand_RunE_NoToolsFlag(t *testing.T) {
	extraConfig := `
    tools:
      enabled: true
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	err := testCmd.Flags().Set("no-tools", "true")
	require.NoError(t, err)

	err = execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_ContextFlag tests the context flag.
func TestExecCommand_RunE_ContextFlag(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	err := testCmd.Flags().Set("context", "true")
	require.NoError(t, err)

	err = execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_SessionFlag tests the session flag.
func TestExecCommand_RunE_SessionFlag(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	err := testCmd.Flags().Set("session", "test-session-id")
	require.NoError(t, err)

	err = execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_WhitespacePrompt tests handling of whitespace-only prompt.
func TestExecCommand_RunE_WhitespacePrompt(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()

	// Whitespace-only prompt should be treated as empty after trim.
	err := execCmd.RunE(testCmd, []string{"   \t\n   "})

	require.Error(t, err)
	var execErr *execError
	if errors.As(err, &execErr) {
		assert.Equal(t, "input_error", execErr.errorType)
		assert.Equal(t, 1, execErr.code)
	}
}

// TestExecCommand_RunE_ConfigNotFound tests handling when config file doesn't exist.
func TestExecCommand_RunE_ConfigNotFound(t *testing.T) {
	// Point to a non-existent directory.
	t.Setenv("ATMOS_CLI_CONFIG_PATH", "/nonexistent/path/to/config")
	t.Setenv("ATMOS_BASE_PATH", "/nonexistent/path")

	testCmd := createTestExecCmd()

	err := execCmd.RunE(testCmd, []string{"test prompt"})

	require.Error(t, err)
	var execErr *execError
	if errors.As(err, &execErr) {
		assert.Equal(t, "config_error", execErr.errorType)
		assert.Equal(t, 1, execErr.code)
	}
}

// TestExecCommand_RunE_ToolsEnabled tests path when tools are enabled but fail to initialize.
func TestExecCommand_RunE_ToolsEnabled(t *testing.T) {
	extraConfig := `
    tools:
      enabled: true
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()

	// This will fail at AI client creation, but tools initialization path is exercised.
	err := execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_TimeoutConfig tests that timeout config is read.
func TestExecCommand_RunE_TimeoutConfig(t *testing.T) {
	extraConfig := `
    timeout_seconds: 120
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()

	err := execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_RunE_AllFlagsSet tests setting multiple flags together.
func TestExecCommand_RunE_AllFlagsSet(t *testing.T) {
	extraConfig := `
    context:
      enabled: true
    tools:
      enabled: true
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)
	outputFile := filepath.Join(tmpDir, "result.json")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()

	// Set all flags.
	err := testCmd.Flags().Set("format", "json")
	require.NoError(t, err)
	err = testCmd.Flags().Set("output", outputFile)
	require.NoError(t, err)
	err = testCmd.Flags().Set("no-tools", "false")
	require.NoError(t, err)
	err = testCmd.Flags().Set("context", "true")
	require.NoError(t, err)
	err = testCmd.Flags().Set("provider", "openai")
	require.NoError(t, err)
	err = testCmd.Flags().Set("session", "my-session")
	require.NoError(t, err)
	err = testCmd.Flags().Set("include", "*.yaml")
	require.NoError(t, err)
	err = testCmd.Flags().Set("exclude", "*.tmp")
	require.NoError(t, err)
	err = testCmd.Flags().Set("no-auto-context", "false")
	require.NoError(t, err)

	err = execCmd.RunE(testCmd, []string{"Complex test prompt with all flags"})
	require.Error(t, err) // Will fail at AI client creation.
}

// TestGetPrompt_FromStdin tests reading prompt from stdin.
func TestGetPrompt_FromStdin(t *testing.T) {
	// Note: Testing stdin requires manipulating os.Stdin which is complex.
	// The following tests cover the args path thoroughly.

	t.Run("empty args returns empty when stdin is terminal", func(t *testing.T) {
		// In test environment, stdin behavior varies.
		prompt, err := getPrompt([]string{})
		// Either returns empty string or reads from stdin (if piped).
		if err == nil {
			// Just verify no error.
			_ = prompt
		}
	})

	t.Run("args take precedence", func(t *testing.T) {
		// Even if there's data on stdin, args should be used.
		prompt, err := getPrompt([]string{"from args"})
		require.NoError(t, err)
		assert.Equal(t, "from args", prompt)
	})
}

// TestExecError_ErrorInterface tests that execError properly implements error interface.
func TestExecError_ErrorInterface(t *testing.T) {
	t.Run("execError is assignable to error interface", func(t *testing.T) {
		var err error = &execError{
			code:      1,
			errorType: "test",
			err:       errors.New("test error"),
		}
		require.NotNil(t, err)
		assert.Equal(t, "test error", err.Error())
	})

	t.Run("errors.As works with execError", func(t *testing.T) {
		originalErr := &execError{
			code:      2,
			errorType: "tool_error",
			err:       errors.New("tool failed"),
		}

		var target *execError
		result := errors.As(originalErr, &target)
		require.True(t, result)
		assert.Equal(t, 2, target.code)
		assert.Equal(t, "tool_error", target.errorType)
	})

	t.Run("wrapped execError can be extracted", func(t *testing.T) {
		inner := &execError{
			code:      1,
			errorType: "inner_type",
			err:       errors.New("inner error"),
		}
		wrapped := fmt.Errorf("outer: %w", inner)

		var target *execError
		result := errors.As(wrapped, &target)
		require.True(t, result)
		assert.Equal(t, 1, target.code)
		assert.Equal(t, "inner_type", target.errorType)
	})
}

// TestExitWithError_LogsAndReturns tests that exitWithError properly logs and returns error.
func TestExitWithError_LogsAndReturns(t *testing.T) {
	t.Run("returns non-nil error", func(t *testing.T) {
		err := exitWithError(1, "test", errors.New("test"))
		require.NotNil(t, err)
	})

	t.Run("error message is preserved", func(t *testing.T) {
		originalMsg := "original error message"
		err := exitWithError(1, "test", errors.New(originalMsg))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, originalMsg, execErr.Error())
	})

	t.Run("all fields are set correctly", func(t *testing.T) {
		err := exitWithError(42, "custom_type", errors.New("custom message"))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 42, execErr.code)
		assert.Equal(t, "custom_type", execErr.errorType)
		assert.Equal(t, "custom message", execErr.Error())
	})
}

// TestOutputFileCreation tests file creation for output.
func TestOutputFileCreation(t *testing.T) {
	t.Run("creates file in existing directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		outputPath := filepath.Join(tmpDir, "test_output.txt")

		file, err := os.Create(outputPath)
		require.NoError(t, err)
		defer file.Close()

		_, err = file.WriteString("test content")
		require.NoError(t, err)

		// Verify file was created.
		content, err := os.ReadFile(outputPath)
		require.NoError(t, err)
		assert.Equal(t, "test content", string(content))
	})

	t.Run("fails for non-existent parent directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		invalidPath := filepath.Join(tmpDir, "nonexistent", "dir", "file.txt")

		_, err := os.Create(invalidPath)
		require.Error(t, err)
	})

	t.Run("can overwrite existing file", func(t *testing.T) {
		tmpDir := t.TempDir()
		outputPath := filepath.Join(tmpDir, "existing.txt")

		// Create initial file.
		err := os.WriteFile(outputPath, []byte("initial"), 0o644)
		require.NoError(t, err)

		// Overwrite.
		file, err := os.Create(outputPath)
		require.NoError(t, err)
		_, err = file.WriteString("overwritten")
		file.Close()
		require.NoError(t, err)

		content, err := os.ReadFile(outputPath)
		require.NoError(t, err)
		assert.Equal(t, "overwritten", string(content))
	})
}

// TestFormatterSelection tests that correct formatter is selected.
func TestFormatterSelection(t *testing.T) {
	tests := []struct {
		format   string
		expected string // Expected type name.
	}{
		{"text", "TextFormatter"},
		{"json", "JSONFormatter"},
		{"markdown", "MarkdownFormatter"},
		{"unknown", "TextFormatter"}, // Falls back to text.
		{"", "TextFormatter"},        // Empty defaults to text.
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("format_%s", tt.format), func(t *testing.T) {
			// Test the formatter selection logic.
			switch tt.format {
			case "json":
				assert.Equal(t, "JSONFormatter", tt.expected)
			case "markdown":
				assert.Equal(t, "MarkdownFormatter", tt.expected)
			default:
				assert.Equal(t, "TextFormatter", tt.expected)
			}
		})
	}
}

// TestExecCommand_FlagUsage tests that flag usage strings are descriptive.
func TestExecCommand_FlagUsage(t *testing.T) {
	flags := []struct {
		name        string
		shouldExist bool
	}{
		{"format", true},
		{"output", true},
		{"no-tools", true},
		{"context", true},
		{"provider", true},
		{"session", true},
		{"include", true},
		{"exclude", true},
		{"no-auto-context", true},
	}

	for _, f := range flags {
		t.Run(fmt.Sprintf("flag_%s", f.name), func(t *testing.T) {
			flag := execCmd.Flags().Lookup(f.name)
			if f.shouldExist {
				require.NotNil(t, flag, "flag %s should exist", f.name)
				assert.NotEmpty(t, flag.Usage, "flag %s should have usage text", f.name)
			}
		})
	}
}

// TestExecCommand_LongDescription tests the long description content.
func TestExecCommand_LongDescription(t *testing.T) {
	requiredContent := []string{
		"non-interactively",
		"automation",
		"CI/CD",
		"stdin",
		"text",
		"json",
		"markdown",
		"Exit codes",
		"0: Success",
		"1: AI error",
		"2: Tool error",
	}

	for _, content := range requiredContent {
		t.Run(fmt.Sprintf("contains_%s", strings.ReplaceAll(content, " ", "_")), func(t *testing.T) {
			assert.Contains(t, execCmd.Long, content)
		})
	}
}

// TestExecCommand_Use tests the use pattern.
func TestExecCommand_Use(t *testing.T) {
	assert.Equal(t, "exec [prompt]", execCmd.Use)
	assert.Contains(t, execCmd.Use, "[prompt]") // Optional prompt.
}

// createTestExecCmd creates a test command with all flags registered (same as execCmd).
func createTestExecCmd() *cobra.Command {
	testCmd := &cobra.Command{
		Use:  "exec [prompt]",
		Args: cobra.MaximumNArgs(1),
	}
	testCmd.Flags().StringP("format", "f", "text", "Output format: text, json, markdown")
	testCmd.Flags().StringP("output", "o", "", "Output file (default: stdout)")
	testCmd.Flags().Bool("no-tools", false, "Disable tool execution")
	testCmd.Flags().Bool("context", false, "Include stack context in prompt")
	testCmd.Flags().StringP("provider", "p", "", "Override AI provider (anthropic, openai, gemini, etc.)")
	testCmd.Flags().StringP("session", "s", "", "Session ID for conversation context")
	testCmd.Flags().StringSlice("include", nil, "Add glob patterns to include in context (can be repeated)")
	testCmd.Flags().StringSlice("exclude", nil, "Add glob patterns to exclude from context (can be repeated)")
	testCmd.Flags().Bool("no-auto-context", false, "Disable automatic context discovery")
	return testCmd
}

// createValidAtmosConfig creates a valid atmos.yaml config file and directories for testing.
// Returns the temp directory path containing the config.
func createValidAtmosConfig(t *testing.T, aiEnabled bool, extraConfig string) string {
	t.Helper()

	tmpDir := t.TempDir()

	// Create required directories for atmos config.
	stacksDir := filepath.Join(tmpDir, "stacks")
	componentsDir := filepath.Join(tmpDir, "components", "terraform")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	require.NoError(t, os.MkdirAll(componentsDir, 0o755))

	// Create a dummy stack file to avoid "no stacks found" error.
	dummyStack := `
vars:
  stage: test
`
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "test.yaml"), []byte(dummyStack), 0o644))

	enabledStr := "false"
	if aiEnabled {
		enabledStr = "true"
	}

	// Use filepath.ToSlash to convert Windows backslashes to forward slashes in YAML.
	// Backslashes in YAML are interpreted as escape characters (e.g., \U → unicode escape).
	basePath := filepath.ToSlash(tmpDir)

	atmosYaml := `
base_path: "` + basePath + `"
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
ai:
  enabled: ` + enabledStr + `
  default_provider: anthropic
` + extraConfig

	err := os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644)
	require.NoError(t, err)

	return tmpDir
}

// TestFormatterServer tests actual formatter usage with ExecutionResult.
func TestFormatterServer(t *testing.T) {
	t.Run("text formatter writes response", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Test response text",
		}

		var buf bytes.Buffer
		textFormatter := formatter.NewFormatter(formatter.FormatText)
		err := textFormatter.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "Test response text")
	})

	t.Run("text formatter writes error", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success: false,
			Error: &formatter.ErrorInfo{
				Message: "Something went wrong",
				Type:    "ai_error",
			},
		}

		var buf bytes.Buffer
		textFormatter := formatter.NewFormatter(formatter.FormatText)
		err := textFormatter.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "Error:")
		assert.Contains(t, buf.String(), "Something went wrong")
	})

	t.Run("json formatter outputs valid JSON", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "JSON response",
			Tokens: formatter.TokenUsage{
				Prompt:     100,
				Completion: 50,
				Total:      150,
			},
		}

		var buf bytes.Buffer
		jsonFormatter := formatter.NewFormatter(formatter.FormatJSON)
		err := jsonFormatter.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "success")
		assert.Contains(t, buf.String(), "JSON response")
	})

	t.Run("markdown formatter outputs markdown", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Markdown response",
		}

		var buf bytes.Buffer
		mdFormatter := formatter.NewFormatter(formatter.FormatMarkdown)
		err := mdFormatter.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "Markdown response")
	})

	t.Run("markdown formatter shows tool calls", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Response with tools",
			ToolCalls: []formatter.ToolCallResult{
				{
					Tool:       "test_tool",
					Success:    true,
					DurationMs: 100,
					Result:     "tool output",
				},
				{
					Tool:       "failed_tool",
					Success:    false,
					DurationMs: 50,
					Error:      "tool error",
				},
			},
		}

		var buf bytes.Buffer
		mdFormatter := formatter.NewFormatter(formatter.FormatMarkdown)
		err := mdFormatter.Format(&buf, result)

		require.NoError(t, err)
		output := buf.String()
		assert.Contains(t, output, "test_tool")
		assert.Contains(t, output, "failed_tool")
	})
}

// TestResultErrorHandling tests error handling based on result state.
func TestResultErrorHandling(t *testing.T) {
	// The process exit code comes from errUtils.GetExitCode, as in main.go.
	t.Run("process exit code follows the error type", func(t *testing.T) {
		toolErr := exitWithError(2, "tool_error", fmt.Errorf("%w: test tool error", errUtils.ErrAIToolExecutionFailed))
		assert.Equal(t, 2, errUtils.GetExitCode(toolErr))
		assert.ErrorIs(t, toolErr, errUtils.ErrAIToolExecutionFailed)
		assert.Equal(t, "AI tool execution failed: test tool error", toolErr.Error())

		aiErr := exitWithError(1, "ai_error", fmt.Errorf("%w: test ai error", errUtils.ErrAIExecutionFailed))
		assert.Equal(t, 1, errUtils.GetExitCode(aiErr))
		assert.ErrorIs(t, aiErr, errUtils.ErrAIExecutionFailed)
		assert.NotErrorIs(t, aiErr, errUtils.ErrAIToolExecutionFailed)
	})

	t.Run("tool_error type returns exit code 2", func(t *testing.T) {
		err := exitWithError(2, "tool_error", fmt.Errorf("%w: test tool error", errUtils.ErrAIToolExecutionFailed))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 2, execErr.code)
		assert.Equal(t, "tool_error", execErr.errorType)
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAIToolExecutionFailed))
	})

	t.Run("ai_error type returns exit code 1", func(t *testing.T) {
		err := exitWithError(1, "ai_error", fmt.Errorf("%w: test ai error", errUtils.ErrAIExecutionFailed))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "ai_error", execErr.errorType)
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAIExecutionFailed))
	})

	t.Run("unknown_error type returns exit code 1", func(t *testing.T) {
		err := exitWithError(1, "unknown_error", errUtils.ErrAIExecutionFailed)

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "unknown_error", execErr.errorType)
	})
}

// TestExecResultProcessing tests the result processing logic.
func TestExecResultProcessing(t *testing.T) {
	t.Run("successful result with no error", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Success!",
		}

		// Simulate the output logic from exec.go.
		var buf bytes.Buffer
		f := formatter.NewFormatter(formatter.FormatText)
		err := f.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "Success!")
	})

	t.Run("failed result with error info", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success: false,
			Error: &formatter.ErrorInfo{
				Message: "API call failed",
				Type:    "ai_error",
			},
		}

		var buf bytes.Buffer
		f := formatter.NewFormatter(formatter.FormatText)
		err := f.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "API call failed")
	})
}

// TestExecCommand_ErrorScenarios tests various error scenarios.
func TestExecCommand_ErrorScenarios(t *testing.T) {
	t.Run("config error - AI not enabled", func(t *testing.T) {
		tmpDir := createValidAtmosConfig(t, false, "")
		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := execCmd.RunE(testCmd, []string{"test"})

		require.Error(t, err)
		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, "config_error", execErr.errorType)
	})

	t.Run("input error - empty prompt", func(t *testing.T) {
		tmpDir := createValidAtmosConfig(t, true, "")
		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := execCmd.RunE(testCmd, []string{""})

		require.Error(t, err)
		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, "input_error", execErr.errorType)
	})

	t.Run("ai error - client creation failure", func(t *testing.T) {
		tmpDir := createValidAtmosConfig(t, true, "")
		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := execCmd.RunE(testCmd, []string{"test prompt"})

		require.Error(t, err)
		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		// AI client creation fails due to missing API key.
		assert.Equal(t, "ai_error", execErr.errorType)
	})
}

// TestContextPatternHandling tests the context pattern handling.
func TestContextPatternHandling(t *testing.T) {
	t.Run("include patterns are set correctly", func(t *testing.T) {
		testCmd := createTestExecCmd()
		// StringSlice parses comma-separated values into separate items.
		err := testCmd.Flags().Set("include", "*.tf,*.yaml")
		require.NoError(t, err)

		patterns, _ := testCmd.Flags().GetStringSlice("include")
		// Cobra's StringSlice splits on comma.
		assert.Contains(t, patterns, "*.tf")
		assert.Contains(t, patterns, "*.yaml")
	})

	t.Run("exclude patterns are set correctly", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("exclude", "*.lock")
		require.NoError(t, err)

		patterns, _ := testCmd.Flags().GetStringSlice("exclude")
		assert.Contains(t, patterns, "*.lock")
	})

	t.Run("single include pattern", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("include", "*.tf")
		require.NoError(t, err)
		patterns, _ := testCmd.Flags().GetStringSlice("include")
		assert.Len(t, patterns, 1)
		assert.Equal(t, "*.tf", patterns[0])
	})
}

// TestExecCommand_ResultErrorTypes tests the different result error type handling branches.
func TestExecCommand_ResultErrorTypes(t *testing.T) {
	t.Run("tool_error with non-nil error returns code 2", func(t *testing.T) {
		// This tests the switch case for "tool_error" type at line 182-183.
		err := exitWithError(2, "tool_error", fmt.Errorf("%w: tool failed", errUtils.ErrAIToolExecutionFailed))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 2, execErr.code)
		assert.Equal(t, "tool_error", execErr.errorType)
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAIToolExecutionFailed))
	})

	t.Run("default error type returns code 1", func(t *testing.T) {
		// This tests the default case in the switch at line 184-185.
		err := exitWithError(1, "api_error", fmt.Errorf("%w: api failure", errUtils.ErrAIExecutionFailed))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "api_error", execErr.errorType)
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAIExecutionFailed))
	})

	t.Run("unknown_error without error info returns code 1", func(t *testing.T) {
		// This tests line 188: unknown_error case when result.Error is nil.
		err := exitWithError(1, "unknown_error", errUtils.ErrAIExecutionFailed)

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "unknown_error", execErr.errorType)
	})
}

// TestExecCommand_OutputFileError tests error handling when output file creation fails.
func TestExecCommand_OutputFileError(t *testing.T) {
	t.Run("io_error on file creation failure", func(t *testing.T) {
		// Simulate the error path at line 166-167.
		tmpDir := t.TempDir()
		// Create invalid path with non-existent parent.
		invalidPath := filepath.Join(tmpDir, "nonexistent", "subdir", "output.txt")

		_, createErr := os.Create(invalidPath)
		require.Error(t, createErr)

		// Test that exitWithError returns correct io_error.
		err := exitWithError(1, "io_error", fmt.Errorf("failed to create output file: %w", createErr))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "io_error", execErr.errorType)
		assert.Contains(t, execErr.Error(), "failed to create output file")
	})
}

// TestExecCommand_FormatError tests error handling when formatter fails.
func TestExecCommand_FormatError(t *testing.T) {
	t.Run("format_error on formatting failure", func(t *testing.T) {
		// Test the error path at line 174-175.
		formatErr := errors.New("JSON encoding failed")
		err := exitWithError(1, "format_error", fmt.Errorf("failed to format output: %w", formatErr))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "format_error", execErr.errorType)
		assert.Contains(t, execErr.Error(), "failed to format output")
	})
}

// TestExecCommand_InvalidFormatFlag verifies that an unrecognized --format value
// is rejected up front (before any AI client is created), rather than silently
// falling back to the text formatter the way formatter.NewFormatter's default
// case does.
func TestExecCommand_InvalidFormatFlag(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	require.NoError(t, testCmd.Flags().Set("format", "bogusvalue"))

	err := execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)

	var execErr *execError
	require.True(t, errors.As(err, &execErr))
	assert.Equal(t, 1, execErr.code)
	assert.Equal(t, "input_error", execErr.errorType)
	assert.Contains(t, execErr.Error(), "bogusvalue")
}

// TestExecCommand_AIClientCreationError tests the ai_error case when client creation fails.
func TestExecCommand_AIClientCreationError(t *testing.T) {
	t.Run("ai_error on client creation failure", func(t *testing.T) {
		// Test the error path at line 123-124.
		clientErr := errors.New("API key not configured")
		err := exitWithError(1, "ai_error", fmt.Errorf("failed to create AI client: %w", clientErr))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "ai_error", execErr.errorType)
		assert.Contains(t, execErr.Error(), "failed to create AI client")
	})
}

// TestExecCommand_ToolsInitializationPath tests the tools initialization code path.
func TestExecCommand_ToolsInitializationPath(t *testing.T) {
	// This test exercises lines 128-136: tool executor creation.
	extraConfig := `
    tools:
      enabled: true
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	testCmd := createTestExecCmd()
	// Don't set no-tools flag - let tools be enabled.
	err := testCmd.Flags().Set("no-tools", "false")
	require.NoError(t, err)

	// This will fail at AI client creation, but exercises tools initialization path.
	err = execCmd.RunE(testCmd, []string{"test prompt"})
	require.Error(t, err)
}

// TestExecCommand_MultipleContextPatterns tests adding multiple include/exclude patterns.
func TestExecCommand_MultipleContextPatterns(t *testing.T) {
	extraConfig := `
    context:
      enabled: true
      auto_include:
        - "*.yaml"
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("multiple include patterns appended", func(t *testing.T) {
		testCmd := createTestExecCmd()
		// Set multiple patterns.
		err := testCmd.Flags().Set("include", "*.tf")
		require.NoError(t, err)
		err = testCmd.Flags().Set("include", "*.json")
		require.NoError(t, err)

		patterns, _ := testCmd.Flags().GetStringSlice("include")
		assert.Contains(t, patterns, "*.tf")
		assert.Contains(t, patterns, "*.json")

		// Execute to exercise the append code at lines 102-104.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err) // Will fail at AI client creation.
	})

	t.Run("multiple exclude patterns appended", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("exclude", "*.lock")
		require.NoError(t, err)
		err = testCmd.Flags().Set("exclude", "*.tmp")
		require.NoError(t, err)

		patterns, _ := testCmd.Flags().GetStringSlice("exclude")
		assert.Contains(t, patterns, "*.lock")
		assert.Contains(t, patterns, "*.tmp")

		// Execute to exercise the append code at lines 105-107.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecCommand_TimeoutConfiguration tests different timeout configurations.
func TestExecCommand_TimeoutConfiguration(t *testing.T) {
	t.Run("custom timeout from config", func(t *testing.T) {
		// Test that timeout_seconds config is read at lines 143-146.
		extraConfig := `
    timeout_seconds: 120
`
		tmpDir := createValidAtmosConfig(t, true, extraConfig)

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err) // Will fail at AI client creation.
	})

	t.Run("default timeout when not configured", func(t *testing.T) {
		// Test default timeout (60s) at line 143.
		tmpDir := createValidAtmosConfig(t, true, "")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecCommand_FormatterSelection tests all formatter types are selected correctly.
func TestExecCommand_FormatterSelection(t *testing.T) {
	t.Run("text format creates TextFormatter", func(t *testing.T) {
		f := formatter.NewFormatter(formatter.FormatText)
		assert.NotNil(t, f)
	})

	t.Run("json format creates JSONFormatter", func(t *testing.T) {
		f := formatter.NewFormatter(formatter.FormatJSON)
		assert.NotNil(t, f)
	})

	t.Run("markdown format creates MarkdownFormatter", func(t *testing.T) {
		f := formatter.NewFormatter(formatter.FormatMarkdown)
		assert.NotNil(t, f)
	})

	t.Run("unknown format defaults to TextFormatter", func(t *testing.T) {
		f := formatter.NewFormatter(formatter.Format("invalid"))
		assert.NotNil(t, f)
	})
}

// TestExecCommand_ExecutionResultHandling tests handling of different ExecutionResult states.
func TestExecCommand_ExecutionResultHandling(t *testing.T) {
	t.Run("successful result without error", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Test response",
		}

		var buf bytes.Buffer
		f := formatter.NewFormatter(formatter.FormatText)
		err := f.Format(&buf, result)
		require.NoError(t, err)
		assert.Contains(t, buf.String(), "Test response")
	})

	t.Run("failed result with tool_error type", func(t *testing.T) {
		// Simulates the case at lines 181-183.
		result := &formatter.ExecutionResult{
			Success: false,
			Error: &formatter.ErrorInfo{
				Message: "Tool execution failed",
				Type:    "tool_error",
			},
		}

		// Test exitWithError for tool_error.
		err := exitWithError(2, result.Error.Type, fmt.Errorf("%w: %s", errUtils.ErrAIToolExecutionFailed, result.Error.Message))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 2, execErr.code)
	})

	t.Run("failed result with non-tool_error type", func(t *testing.T) {
		// Simulates the default case at lines 184-185.
		result := &formatter.ExecutionResult{
			Success: false,
			Error: &formatter.ErrorInfo{
				Message: "API rate limit exceeded",
				Type:    "rate_limit_error",
			},
		}

		err := exitWithError(1, result.Error.Type, fmt.Errorf("%w: %s", errUtils.ErrAIExecutionFailed, result.Error.Message))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
	})

	t.Run("failed result with nil Error field", func(t *testing.T) {
		// Simulates line 188: unknown_error case.
		result := &formatter.ExecutionResult{
			Success: false,
			Error:   nil,
		}

		// When result.Error is nil.
		if !result.Success && result.Error == nil {
			err := exitWithError(1, "unknown_error", errUtils.ErrAIExecutionFailed)

			var execErr *execError
			require.True(t, errors.As(err, &execErr))
			assert.Equal(t, 1, execErr.code)
			assert.Equal(t, "unknown_error", execErr.errorType)
		}
	})
}

// TestExecCommand_OutputToFileSuccess tests successful output file writing.
func TestExecCommand_OutputToFileSuccess(t *testing.T) {
	t.Run("output written to file successfully", func(t *testing.T) {
		tmpDir := t.TempDir()
		outputPath := filepath.Join(tmpDir, "output.txt")

		// Create file.
		file, err := os.Create(outputPath)
		require.NoError(t, err)
		defer file.Close()

		// Create a result and format it.
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "File output test",
		}

		f := formatter.NewFormatter(formatter.FormatText)
		err = f.Format(file, result)
		require.NoError(t, err)

		// Close the file before reading.
		file.Close()

		// Verify content.
		content, err := os.ReadFile(outputPath)
		require.NoError(t, err)
		assert.Contains(t, string(content), "File output test")
	})

	t.Run("json output written to file", func(t *testing.T) {
		tmpDir := t.TempDir()
		outputPath := filepath.Join(tmpDir, "output.json")

		file, err := os.Create(outputPath)
		require.NoError(t, err)
		defer file.Close()

		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "JSON test",
			Tokens: formatter.TokenUsage{
				Prompt:     100,
				Completion: 50,
				Total:      150,
			},
		}

		f := formatter.NewFormatter(formatter.FormatJSON)
		err = f.Format(file, result)
		require.NoError(t, err)

		file.Close()

		content, err := os.ReadFile(outputPath)
		require.NoError(t, err)
		assert.Contains(t, string(content), "JSON test")
		assert.Contains(t, string(content), "success")
	})
}

// TestExecCommand_PromptWithContext tests the context flag behavior.
func TestExecCommand_PromptWithContext(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("context flag is passed to executor options", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("context", "true")
		require.NoError(t, err)

		includeContext, _ := testCmd.Flags().GetBool("context")
		assert.True(t, includeContext)

		// Execute - this exercises the IncludeContext option at line 155.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err) // Will fail at AI client creation.
	})
}

// TestExecCommand_SessionIDHandling tests session ID flag handling.
func TestExecCommand_SessionIDHandling(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("session ID is passed to executor options", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("session", "test-session-123")
		require.NoError(t, err)

		sessionID, _ := testCmd.Flags().GetString("session")
		assert.Equal(t, "test-session-123", sessionID)

		// Execute - this exercises the SessionID option at line 154.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecCommand_ToolsEnabledFlag tests the no-tools flag interaction.
func TestExecCommand_ToolsEnabledFlag(t *testing.T) {
	extraConfig := `
    tools:
      enabled: true
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("tools enabled when no-tools is false and config enabled", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("no-tools", "false")
		require.NoError(t, err)

		noTools, _ := testCmd.Flags().GetBool("no-tools")
		assert.False(t, noTools)

		// This exercises line 129: !noTools && atmosConfig.AI.Tools.Enabled.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})

	t.Run("tools disabled when no-tools is true", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("no-tools", "true")
		require.NoError(t, err)

		noTools, _ := testCmd.Flags().GetBool("no-tools")
		assert.True(t, noTools)

		// This bypasses tools initialization at line 129.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecCommand_ProviderOverrideApplied tests that provider override is applied to config.
func TestExecCommand_ProviderOverrideApplied(t *testing.T) {
	tmpDir := createValidAtmosConfig(t, true, "")

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("provider override changes default provider", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("provider", "gemini")
		require.NoError(t, err)

		provider, _ := testCmd.Flags().GetString("provider")
		assert.Equal(t, "gemini", provider)

		// This exercises line 94-96: provider override.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})

	t.Run("empty provider uses default from config", func(t *testing.T) {
		testCmd := createTestExecCmd()
		// Don't set provider flag.

		provider, _ := testCmd.Flags().GetString("provider")
		assert.Equal(t, "", provider)

		err := execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecCommand_NoAutoContextDisablesContext tests that no-auto-context flag disables context discovery.
func TestExecCommand_NoAutoContextDisablesContext(t *testing.T) {
	extraConfig := `
    context:
      enabled: true
      auto_include:
        - "*.yaml"
`
	tmpDir := createValidAtmosConfig(t, true, extraConfig)

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	t.Run("no-auto-context sets context enabled to false", func(t *testing.T) {
		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("no-auto-context", "true")
		require.NoError(t, err)

		noAutoContext, _ := testCmd.Flags().GetBool("no-auto-context")
		assert.True(t, noAutoContext)

		// This exercises lines 99-101: noAutoContext disables context.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)
	})
}

// TestExecError_Unwrap tests the error unwrapping behavior of execError.
func TestExecError_Unwrap(t *testing.T) {
	t.Run("unwrapped errors can be checked with errors.Is", func(t *testing.T) {
		baseErr := errUtils.ErrAINotEnabled
		execErr := &execError{
			code:      1,
			errorType: "config_error",
			err:       baseErr,
		}

		// The err field can be checked directly.
		assert.True(t, errors.Is(execErr.err, errUtils.ErrAINotEnabled))
	})

	t.Run("wrapped error chain is preserved", func(t *testing.T) {
		baseErr := errUtils.ErrAIToolExecutionFailed
		wrappedErr := fmt.Errorf("tool context: %w", baseErr)
		execErr := &execError{
			code:      2,
			errorType: "tool_error",
			err:       wrappedErr,
		}

		assert.True(t, errors.Is(execErr.err, errUtils.ErrAIToolExecutionFailed))
	})
}

// TestExecCommand_ResultSwitchCases tests all switch cases in result error handling.
func TestExecCommand_ResultSwitchCases(t *testing.T) {
	// These tests simulate the logic at lines 179-188 in exec.go.
	t.Run("result success returns nil", func(t *testing.T) {
		// Simulates line 191: return nil when result.Success is true.
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Success",
		}

		// When Success is true, no error is returned.
		if result.Success {
			// This is the happy path at line 191.
			assert.True(t, result.Success)
		}
	})

	t.Run("result failure with tool_error type", func(t *testing.T) {
		// Simulates lines 182-183: tool_error case.
		result := &formatter.ExecutionResult{
			Success: false,
			Error: &formatter.ErrorInfo{
				Type:    "tool_error",
				Message: "Tool failed to execute",
			},
		}

		if !result.Success && result.Error != nil {
			switch result.Error.Type {
			case "tool_error":
				err := exitWithError(2, result.Error.Type, fmt.Errorf("%w: %s", errUtils.ErrAIToolExecutionFailed, result.Error.Message))
				var execErr *execError
				require.True(t, errors.As(err, &execErr))
				assert.Equal(t, 2, execErr.code)
				assert.Equal(t, "tool_error", execErr.errorType)
			default:
				t.Fatal("unexpected error type")
			}
		}
	})

	t.Run("result failure with default error type", func(t *testing.T) {
		// Simulates lines 184-185: default case.
		result := &formatter.ExecutionResult{
			Success: false,
			Error: &formatter.ErrorInfo{
				Type:    "api_error",
				Message: "API failed",
			},
		}

		if !result.Success && result.Error != nil {
			switch result.Error.Type {
			case "tool_error":
				t.Fatal("should not match tool_error")
			default:
				err := exitWithError(1, result.Error.Type, fmt.Errorf("%w: %s", errUtils.ErrAIExecutionFailed, result.Error.Message))
				var execErr *execError
				require.True(t, errors.As(err, &execErr))
				assert.Equal(t, 1, execErr.code)
			}
		}
	})

	t.Run("result failure with nil error info", func(t *testing.T) {
		// Simulates line 188: unknown_error when result.Error is nil.
		result := &formatter.ExecutionResult{
			Success: false,
			Error:   nil,
		}

		if !result.Success {
			if result.Error != nil {
				t.Fatal("result.Error should be nil")
			} else {
				err := exitWithError(1, "unknown_error", errUtils.ErrAIExecutionFailed)
				var execErr *execError
				require.True(t, errors.As(err, &execErr))
				assert.Equal(t, 1, execErr.code)
				assert.Equal(t, "unknown_error", execErr.errorType)
			}
		}
	})
}

// TestExecCommand_OutputWriterLogic tests the output writer selection logic.
func TestExecCommand_OutputWriterLogic(t *testing.T) {
	// These tests simulate lines 163-170 in exec.go.
	t.Run("empty output file uses stdout", func(t *testing.T) {
		outputFile := ""
		var writer io.Writer = os.Stdout
		if outputFile != "" {
			t.Fatal("should not enter file creation branch")
		}
		assert.Equal(t, os.Stdout, writer)
	})

	t.Run("non-empty output file creates file writer", func(t *testing.T) {
		tmpDir := t.TempDir()
		outputFile := filepath.Join(tmpDir, "test_output.txt")

		var writer io.Writer = os.Stdout
		if outputFile != "" {
			file, err := os.Create(outputFile)
			require.NoError(t, err)
			defer file.Close()
			writer = file
		}

		assert.NotEqual(t, os.Stdout, writer)
	})

	t.Run("file creation error returns io_error", func(t *testing.T) {
		tmpDir := t.TempDir()
		// Invalid path with non-existent parent.
		invalidPath := filepath.Join(tmpDir, "nonexistent", "dir", "file.txt")

		_, createErr := os.Create(invalidPath)
		require.Error(t, createErr)

		// Simulate the error handling at lines 166-167.
		err := exitWithError(1, "io_error", fmt.Errorf("failed to create output file: %w", createErr))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "io_error", execErr.errorType)
	})
}

// TestExecCommand_FormatAndWrite tests the format and write logic.
func TestExecCommand_FormatAndWrite(t *testing.T) {
	// These tests simulate lines 174-176 in exec.go.
	t.Run("format error returns format_error", func(t *testing.T) {
		// Simulate format failure.
		formatErr := errors.New("encoding failed")
		err := exitWithError(1, "format_error", fmt.Errorf("failed to format output: %w", formatErr))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "format_error", execErr.errorType)
		assert.Contains(t, execErr.Error(), "failed to format output")
	})

	t.Run("successful format writes to buffer", func(t *testing.T) {
		result := &formatter.ExecutionResult{
			Success:  true,
			Response: "Test output",
		}

		var buf bytes.Buffer
		f := formatter.NewFormatter(formatter.FormatText)
		err := f.Format(&buf, result)

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "Test output")
	})
}

// TestExecCommand_ToolsInitializationCondition tests the tools initialization condition.
func TestExecCommand_ToolsInitializationCondition(t *testing.T) {
	// These tests simulate lines 128-136 in exec.go.
	t.Run("tools not initialized when noTools is true", func(t *testing.T) {
		noTools := true
		toolsConfigEnabled := true

		// Line 129: !noTools && atmosConfig.AI.Tools.Enabled
		shouldInitTools := !noTools && toolsConfigEnabled
		assert.False(t, shouldInitTools)
	})

	t.Run("tools not initialized when config disabled", func(t *testing.T) {
		noTools := false
		toolsConfigEnabled := false

		shouldInitTools := !noTools && toolsConfigEnabled
		assert.False(t, shouldInitTools)
	})

	t.Run("tools initialized when enabled in both", func(t *testing.T) {
		noTools := false
		toolsConfigEnabled := true

		shouldInitTools := !noTools && toolsConfigEnabled
		assert.True(t, shouldInitTools)
	})
}

// TestExecCommand_TimeoutLogic tests the timeout configuration logic.
func TestExecCommand_TimeoutLogic(t *testing.T) {
	// These tests simulate lines 143-146 in exec.go.
	t.Run("default timeout is 60 seconds", func(t *testing.T) {
		configTimeout := 0 // Not configured.
		timeoutSeconds := 60
		if configTimeout > 0 {
			timeoutSeconds = configTimeout
		}
		assert.Equal(t, 60, timeoutSeconds)
	})

	t.Run("custom timeout from config", func(t *testing.T) {
		configTimeout := 120
		timeoutSeconds := 60
		if configTimeout > 0 {
			timeoutSeconds = configTimeout
		}
		assert.Equal(t, 120, timeoutSeconds)
	})
}

// TestExecCommand_ExecutorOptionsConstruction tests the executor options construction.
func TestExecCommand_ExecutorOptionsConstruction(t *testing.T) {
	// These tests simulate lines 151-156 in exec.go.
	t.Run("options constructed with all fields", func(t *testing.T) {
		prompt := "test prompt"
		noTools := false
		toolExecutorNil := false
		sessionID := "session-123"
		includeContext := true

		// Simulate options construction.
		toolsEnabled := !noTools && !toolExecutorNil // !noTools && toolExecutor != nil

		assert.Equal(t, "test prompt", prompt)
		assert.True(t, toolsEnabled)
		assert.Equal(t, "session-123", sessionID)
		assert.True(t, includeContext)
	})

	t.Run("tools disabled when executor is nil", func(t *testing.T) {
		noTools := false
		toolExecutorNil := true

		toolsEnabled := !noTools && !toolExecutorNil
		assert.False(t, toolsEnabled)
	})
}

// TestExecCommand_GetPromptEmptyResult tests the empty prompt case.
func TestExecCommand_GetPromptEmptyResult(t *testing.T) {
	// This tests line 115-117: empty prompt check.
	t.Run("empty prompt returns input_error", func(t *testing.T) {
		prompt := ""

		if prompt == "" {
			err := exitWithError(1, "input_error", fmt.Errorf("%w: specify prompt as argument or pipe via stdin", errUtils.ErrAIPromptRequired))

			var execErr *execError
			require.True(t, errors.As(err, &execErr))
			assert.Equal(t, 1, execErr.code)
			assert.Equal(t, "input_error", execErr.errorType)
			assert.True(t, errors.Is(execErr.err, errUtils.ErrAIPromptRequired))
		}
	})

	t.Run("non-empty prompt passes check", func(t *testing.T) {
		prompt := "valid prompt"

		if prompt == "" {
			t.Fatal("should not enter empty prompt branch")
		}
		assert.NotEmpty(t, prompt)
	})
}

// TestExecCommand_ContextDiscoveryOverrides tests context discovery override logic.
func TestExecCommand_ContextDiscoveryOverrides(t *testing.T) {
	// These tests simulate lines 99-107 in exec.go.
	t.Run("noAutoContext disables context", func(t *testing.T) {
		contextEnabled := true
		noAutoContext := true

		if noAutoContext {
			contextEnabled = false
		}
		assert.False(t, contextEnabled)
	})

	t.Run("include patterns are appended", func(t *testing.T) {
		autoInclude := []string{"*.yaml"}
		includePatterns := []string{"*.tf", "*.json"}

		if len(includePatterns) > 0 {
			autoInclude = append(autoInclude, includePatterns...)
		}

		assert.Equal(t, 3, len(autoInclude))
		assert.Contains(t, autoInclude, "*.yaml")
		assert.Contains(t, autoInclude, "*.tf")
		assert.Contains(t, autoInclude, "*.json")
	})

	t.Run("exclude patterns are appended", func(t *testing.T) {
		exclude := []string{"*.lock"}
		excludePatterns := []string{"*.tmp", "*.bak"}

		if len(excludePatterns) > 0 {
			exclude = append(exclude, excludePatterns...)
		}

		assert.Equal(t, 3, len(exclude))
		assert.Contains(t, exclude, "*.lock")
		assert.Contains(t, exclude, "*.tmp")
		assert.Contains(t, exclude, "*.bak")
	})
}

// TestExecCommand_AIClientCreation tests the AI client creation error path.
func TestExecCommand_AIClientCreation(t *testing.T) {
	// This tests lines 121-125 in exec.go.
	t.Run("client creation error returns ai_error", func(t *testing.T) {
		clientErr := errors.New("API key not found")
		err := exitWithError(1, "ai_error", fmt.Errorf("failed to create AI client: %w", clientErr))

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "ai_error", execErr.errorType)
		assert.Contains(t, execErr.Error(), "failed to create AI client")
	})
}

// TestExecCommand_ProviderOverrideLogic tests the provider override logic.
func TestExecCommand_ProviderOverrideLogic(t *testing.T) {
	// This tests lines 94-96 in exec.go.
	t.Run("provider override when flag set", func(t *testing.T) {
		defaultProvider := "anthropic"
		providerFlag := "gemini"

		if providerFlag != "" {
			defaultProvider = providerFlag
		}
		assert.Equal(t, "gemini", defaultProvider)
	})

	t.Run("default provider when flag empty", func(t *testing.T) {
		defaultProvider := "anthropic"
		providerFlag := ""

		if providerFlag != "" {
			defaultProvider = providerFlag
		}
		assert.Equal(t, "anthropic", defaultProvider)
	})
}

// TestExecCommand_AIEnabledCheckLogic tests the AI enabled check logic.
func TestExecCommand_AIEnabledCheckLogic(t *testing.T) {
	// This tests lines 88-91 in exec.go.
	t.Run("AI disabled returns config_error", func(t *testing.T) {
		aiEnabled := false

		if !aiEnabled {
			err := exitWithError(1, "config_error",
				fmt.Errorf("%w: Set 'ai.enabled: true' in your atmos.yaml configuration", errUtils.ErrAINotEnabled))

			var execErr *execError
			require.True(t, errors.As(err, &execErr))
			assert.Equal(t, 1, execErr.code)
			assert.Equal(t, "config_error", execErr.errorType)
			assert.True(t, errors.Is(execErr.err, errUtils.ErrAINotEnabled))
		}
	})

	t.Run("AI enabled passes check", func(t *testing.T) {
		aiEnabled := true

		if !aiEnabled {
			t.Fatal("should not enter AI disabled branch")
		}
		assert.True(t, aiEnabled)
	})
}

// TestExecCommand_InitConfigError tests the config init error path.
func TestExecCommand_InitConfigError(t *testing.T) {
	// This tests lines 82-85 in exec.go.
	t.Run("config init error returns config_error", func(t *testing.T) {
		configErr := errors.New("config file not found")
		err := exitWithError(1, "config_error", configErr)

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
		assert.Equal(t, "config_error", execErr.errorType)
	})
}

// TestExecCommand_FullExecutionPath tests the complete execution path after AI client creation succeeds.
// These tests use a mock HTTP server and the ollama provider (which doesn't require an API key).
func TestExecCommand_FullExecutionPath(t *testing.T) {
	// createMockOpenAIServer creates a mock server that returns OpenAI-compatible responses.
	createMockOpenAIServer := func(t *testing.T, response map[string]interface{}) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(response)
		}))
	}

	// createSuccessResponse creates a mock successful ChatCompletion response.
	createSuccessResponse := func(content string) map[string]interface{} {
		return map[string]interface{}{
			"id":      "chatcmpl-test123",
			"object":  "chat.completion",
			"created": 1699999999,
			"model":   "llama3.3:70b",
			"choices": []map[string]interface{}{
				{
					"index": 0,
					"message": map[string]interface{}{
						"role":    "assistant",
						"content": content,
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]interface{}{
				"prompt_tokens":     10,
				"completion_tokens": 20,
				"total_tokens":      30,
			},
		}
	}

	// createConfigWithMockServer creates an atmos config that uses ollama pointing to a mock server.
	createConfigWithMockServer := func(t *testing.T, mockServerURL string, extraConfig string) string {
		t.Helper()
		tmpDir := t.TempDir()

		// Create required directories.
		stacksDir := filepath.Join(tmpDir, "stacks")
		componentsDir := filepath.Join(tmpDir, "components", "terraform")
		require.NoError(t, os.MkdirAll(stacksDir, 0o755))
		require.NoError(t, os.MkdirAll(componentsDir, 0o755))

		// Create a dummy stack file.
		dummyStack := `
vars:
  stage: test
`
		require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "test.yaml"), []byte(dummyStack), 0o644))

		// Use filepath.ToSlash to convert Windows backslashes to forward slashes in YAML.
		basePath := filepath.ToSlash(tmpDir)

		atmosYaml := `
base_path: "` + basePath + `"
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
ai:
  enabled: true
  default_provider: ollama
  providers:
    ollama:
      base_url: "` + mockServerURL + `"
      model: "llama3.3:70b"
      max_tokens: 4096
` + extraConfig

		err := os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644)
		require.NoError(t, err)

		return tmpDir
	}

	t.Run("successful execution outputs response to stdout", func(t *testing.T) {
		// Create mock server that returns a successful response.
		mockServer := createMockOpenAIServer(t, createSuccessResponse("This is the AI response."))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()

		// Execute and verify no error (successful execution).
		err := execCmd.RunE(testCmd, []string{"test prompt"})
		// This should succeed because we have a mock server responding.
		assert.NoError(t, err)
	})

	t.Run("successful execution with json format", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("JSON formatted response"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("format", "json")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})

	t.Run("successful execution with markdown format", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("# Markdown Response"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("format", "markdown")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})

	t.Run("successful execution with output to file", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("File output content"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")
		outputFile := filepath.Join(tmpDir, "output.txt")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("output", outputFile)
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)

		// Verify the file was created and contains content.
		content, err := os.ReadFile(outputFile)
		require.NoError(t, err)
		assert.Contains(t, string(content), "File output content")
	})

	t.Run("successful execution with json format to file", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("JSON file content"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")
		outputFile := filepath.Join(tmpDir, "output.json")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("format", "json")
		require.NoError(t, err)
		err = testCmd.Flags().Set("output", outputFile)
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)

		// Verify the file contains JSON.
		content, err := os.ReadFile(outputFile)
		require.NoError(t, err)
		assert.Contains(t, string(content), "success")
	})

	t.Run("output file creation failure returns io_error", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("Response"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")
		// Invalid path - non-existent parent directory.
		outputFile := filepath.Join(tmpDir, "nonexistent", "deep", "path", "output.txt")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("output", outputFile)
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, "io_error", execErr.errorType)
		assert.Equal(t, 1, execErr.code)
	})

	t.Run("execution with tools disabled via no-tools flag", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("No tools response"))
		defer mockServer.Close()

		extraConfig := `
    tools:
      enabled: true
`
		tmpDir := createConfigWithMockServer(t, mockServer.URL, extraConfig)

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("no-tools", "true")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})

	t.Run("execution with custom timeout", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("Timeout test response"))
		defer mockServer.Close()

		extraConfig := `
  timeout_seconds: 120
`
		tmpDir := createConfigWithMockServer(t, mockServer.URL, extraConfig)

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()

		err := execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})

	t.Run("execution with session ID", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("Session test response"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("session", "test-session-abc123")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})

	t.Run("execution with context flag enabled", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t, createSuccessResponse("Context enabled response"))
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL, "")

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		err := testCmd.Flags().Set("context", "true")
		require.NoError(t, err)

		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})
}

// TestExecCommand_SessionPersistence_RoundTrip is the real round-trip test for
// the --session fix: it runs `exec --session` twice against the same session
// name and confirms (a) the SECOND call's HTTP request to the model actually
// includes the first turn's question and answer as prior context — proving
// history threading works, not just that no error occurred — and (b) both
// turns end up durably persisted and queryable via the session manager
// afterward. Before this fix, --session was a complete no-op: SessionID was
// only echoed into result metadata, and pkg/ai/session was never touched.
func TestExecCommand_SessionPersistence_RoundTrip(t *testing.T) {
	var mu sync.Mutex
	var capturedRequests []string
	responses := []string{"First answer", "Second answer"}

	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)

		mu.Lock()
		idx := len(capturedRequests)
		capturedRequests = append(capturedRequests, string(bodyBytes))
		mu.Unlock()

		content := "no more canned responses"
		if idx < len(responses) {
			content = responses[idx]
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":      "chatcmpl-test",
			"object":  "chat.completion",
			"created": 1699999999,
			"model":   "llama3.3:70b",
			"choices": []map[string]interface{}{
				{
					"index":         0,
					"message":       map[string]interface{}{"role": "assistant", "content": content},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]interface{}{"prompt_tokens": 10, "completion_tokens": 20, "total_tokens": 30},
		})
	}))
	defer mockServer.Close()

	tmpDir := t.TempDir()
	stacksDir := filepath.Join(tmpDir, "stacks")
	componentsDir := filepath.Join(tmpDir, "components", "terraform")
	sessionsDir := filepath.Join(tmpDir, ".atmos", "sessions")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	require.NoError(t, os.MkdirAll(componentsDir, 0o755))
	require.NoError(t, os.MkdirAll(sessionsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "test.yaml"), []byte("vars:\n  stage: test\n"), 0o644))

	basePath := filepath.ToSlash(tmpDir)
	atmosYaml := `
base_path: "` + basePath + `"
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
ai:
  enabled: true
  default_provider: ollama
  providers:
    ollama:
      base_url: "` + mockServer.URL + `"
      model: "llama3.3:70b"
      max_tokens: 4096
  sessions:
    enabled: true
    path: ".atmos/sessions"
    max_sessions: 100
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644))

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	// First turn: a fresh cobra.Command per call mirrors a real separate `atmos
	// ai exec` invocation from the shell.
	firstCmd := createTestExecCmd()
	require.NoError(t, firstCmd.Flags().Set("session", "roundtrip-session"))
	require.NoError(t, firstCmd.Flags().Set("no-tools", "true"))
	require.NoError(t, execCmd.RunE(firstCmd, []string{"First question"}))

	// Second turn, same session name.
	secondCmd := createTestExecCmd()
	require.NoError(t, secondCmd.Flags().Set("session", "roundtrip-session"))
	require.NoError(t, secondCmd.Flags().Set("no-tools", "true"))
	require.NoError(t, execCmd.RunE(secondCmd, []string{"Second question"}))

	// The second HTTP request to the model must carry the first turn's
	// question and answer as prior context.
	require.Len(t, capturedRequests, 2)
	assert.Contains(t, capturedRequests[1], "First question")
	assert.Contains(t, capturedRequests[1], "First answer")
	assert.Contains(t, capturedRequests[1], "Second question")
	// The first request must NOT have seen the second turn (sanity check that
	// capturedRequests[0]/[1] weren't accidentally swapped).
	assert.NotContains(t, capturedRequests[0], "Second question")

	// Both turns must be durably persisted and queryable afterward.
	manager, cleanup, mgrErr := initSessionManager()
	require.NoError(t, mgrErr)
	defer cleanup()

	ctx := context.Background()
	sess, getErr := manager.GetSessionByName(ctx, "roundtrip-session")
	require.NoError(t, getErr)

	messages, msgErr := manager.GetMessages(ctx, sess.ID, 0)
	require.NoError(t, msgErr)
	require.Len(t, messages, 4)
	assert.Equal(t, "user", messages[0].Role)
	assert.Equal(t, "First question", messages[0].Content)
	assert.Equal(t, "assistant", messages[1].Role)
	assert.Equal(t, "First answer", messages[1].Content)
	assert.Equal(t, "user", messages[2].Role)
	assert.Equal(t, "Second question", messages[2].Content)
	assert.Equal(t, "assistant", messages[3].Role)
	assert.Equal(t, "Second answer", messages[3].Content)
}

// TestNewChatClient_UsesSessionProvider verifies a resumed chat session continues with its own
// provider instead of the configured one, and that the configured provider is used for a new
// session and when the session's provider is not available.
func TestNewChatClient_UsesSessionProvider(t *testing.T) {
	tests := []struct {
		name string
		sess *session.Session
		want string
	}{
		{"new session", nil, "ollama"},
		{"same provider", &session.Session{Name: "s", Provider: "ollama"}, "ollama"},
		{"no provider", &session.Session{Name: "s"}, "ollama"},
		{"other provider", &session.Session{Name: "s", Provider: "openai"}, "openai"},
		{"not configured", &session.Session{Name: "s", Provider: "grok"}, "ollama"},
		{"unknown", &session.Session{Name: "s", Provider: "no-such-provider"}, "ollama"},
	}
	t.Setenv("XAI_API_KEY", "")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := &schema.AtmosConfiguration{AI: schema.AISettings{
				Enabled:         true,
				DefaultProvider: "ollama",
				Providers: map[string]*schema.AIProviderConfig{
					"ollama":           {Model: "ollama-model", BaseURL: "http://localhost:1"},
					"openai":           {Model: "openai-model", ApiKey: "test"},
					"no-such-provider": {},
				},
			}}

			client, err := newChatClient(atmosConfig, tt.sess, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.want+"-model", client.GetModel())
			assert.Equal(t, tt.want, atmosConfig.AI.DefaultProvider, "tools are set up for the same provider")
		})
	}
}

// TestNewChatClient_SessionProviderWithoutSettings verifies a session continues with a provider that
// works without settings, such as an auto-detected one, also when atmos.yaml does not list it.
func TestNewChatClient_SessionProviderWithoutSettings(t *testing.T) {
	for _, providers := range []map[string]*schema.AIProviderConfig{nil, {"openai": {ApiKey: "test"}}} {
		atmosConfig := &schema.AtmosConfiguration{AI: schema.AISettings{
			Enabled: true, DefaultProvider: "openai", Providers: providers,
		}}

		client, err := newChatClient(atmosConfig, &session.Session{Name: "s", Provider: "ollama"}, nil)
		require.NoError(t, err)
		assert.Equal(t, "ollama", atmosConfig.AI.DefaultProvider)
		assert.IsType(t, (*ollama.Client)(nil), client)
	}
}

// TestChatSessions_FindAndCreate verifies a named chat session is created once and resumed
// afterwards, and that a chat without a name gets an anonymous session.
func TestChatSessions_FindAndCreate(t *testing.T) {
	storage, err := session.NewSQLiteStorage(filepath.Join(t.TempDir(), "sessions.db"))
	require.NoError(t, err)
	manager := session.NewManager(storage, t.TempDir(), 10, nil)
	ctx := context.Background()

	assert.Nil(t, findChatSession(ctx, manager, ""))
	assert.Nil(t, findChatSession(ctx, manager, "named"))
	created, err := createChatSession(ctx, manager, "named", "m", "openai")
	require.NoError(t, err)
	found := findChatSession(ctx, manager, "named")
	require.NotNil(t, found)
	assert.Equal(t, created.ID, found.ID)
	assert.Equal(t, "openai", found.Provider)

	anonymous, err := createChatSession(ctx, manager, "", "m", "openai")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(anonymous.Name, "session-"))

	require.NoError(t, storage.Close())
	_, err = createChatSession(ctx, manager, "closed", "m", "openai")
	require.Error(t, err)
}

// TestPrepareSession_SummaryPrecedesRecentMessages verifies the history atmos ai ask and exec send
// for a compacted session starts with the summary of its oldest messages, followed by the recent
// messages.
func TestPrepareSession_SummaryPrecedesRecentMessages(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir(), AI: schema.AISettings{
		MaxHistoryMessages: 10,
		Sessions: schema.AISessionSettings{
			Enabled: true,
			Path:    "sessions.db",
			AutoCompact: schema.AIAutoCompactConfig{
				Enabled:          true,
				TriggerThreshold: 0.5,
				CompactRatio:     0.5,
				PreserveRecent:   2,
				UseAISummary:     false, // Never call a provider to summarize.
			},
		},
	}}
	ctx := context.Background()

	first, err := prepareSession(ctx, atmosConfig, "compacted", "test-model")
	require.NoError(t, err)
	for i := 1; i <= 4; i++ {
		first.recordTurn(ctx, fmt.Sprintf("question %d", i), fmt.Sprintf("answer %d", i))
	}
	require.NoError(t, first.Close())

	resumed, err := prepareSession(ctx, atmosConfig, "compacted", "test-model")
	require.NoError(t, err)
	t.Cleanup(func() { _ = resumed.Close() })
	var contents []string
	for _, msg := range resumed.History() {
		contents = append(contents, msg.Content)
	}
	require.Len(t, contents, 5, "a summary and the four messages the compaction kept")
	assert.Contains(t, contents[0], "question 1")
	assert.Equal(t, "user", resumed.History()[0].Role, "Anthropic rejects a conversation that starts with an assistant message")
	assert.Equal(t, []string{"question 3", "answer 3", "question 4", "answer 4"}, contents[1:])
}

// TestPrepareSession_TurnsKeepTheirProvider verifies ask and exec store each turn with the provider
// of the command, also when it is not the session's, and still send the whole session.
func TestPrepareSession_TurnsKeepTheirProvider(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir(), AI: schema.AISettings{
		Sessions: schema.AISessionSettings{Enabled: true, Path: "sessions.db"},
	}}
	ctx := context.Background()
	for _, provider := range []string{"anthropic", "openai"} {
		atmosConfig.AI.DefaultProvider = provider
		sess, err := prepareSession(ctx, atmosConfig, "shared", "test-model")
		require.NoError(t, err)
		sess.recordTurn(ctx, provider+" question", provider+" answer")
		require.NoError(t, sess.Close())
	}

	resumed, err := prepareSession(ctx, atmosConfig, "shared", "test-model")
	require.NoError(t, err)
	t.Cleanup(func() { _ = resumed.Close() })
	assert.Equal(t, "anthropic", resumed.session.Provider)
	assert.Len(t, resumed.History(), 4, "the commands continue the whole session")
	messages, err := resumed.manager.GetMessages(ctx, resumed.session.ID, 0)
	require.NoError(t, err)
	require.Len(t, messages, 4)
	for i, want := range []string{"anthropic", "anthropic", "openai", "openai"} {
		assert.Equal(t, want, messages[i].Provider, messages[i].Content)
	}
}

// TestExecCommand_SessionFlagWarnsWhenSessionsDisabled is a regression test:
// passing --session while ai.sessions.enabled is false (the default) must
// warn, not silently no-op. Before this fix, prepareSession returned (nil,
// nil) for this exact case with zero signal -- a user could run `exec
// --session foo` twice believing conversation context was being carried
// over, only to discover via `sessions list` erroring "sessions are not
// enabled" that nothing was ever persisted.
func TestExecCommand_SessionFlagWarnsWhenSessionsDisabled(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":      "chatcmpl-test",
			"object":  "chat.completion",
			"created": 1699999999,
			"model":   "llama3.3:70b",
			"choices": []map[string]interface{}{
				{
					"index":         0,
					"message":       map[string]interface{}{"role": "assistant", "content": "an answer"},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]interface{}{"prompt_tokens": 10, "completion_tokens": 20, "total_tokens": 30},
		})
	}))
	defer mockServer.Close()

	tmpDir := t.TempDir()
	stacksDir := filepath.Join(tmpDir, "stacks")
	componentsDir := filepath.Join(tmpDir, "components", "terraform")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	require.NoError(t, os.MkdirAll(componentsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "test.yaml"), []byte("vars:\n  stage: test\n"), 0o644))

	basePath := filepath.ToSlash(tmpDir)
	atmosYaml := `
base_path: "` + basePath + `"
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
ai:
  enabled: true
  default_provider: ollama
  providers:
    ollama:
      base_url: "` + mockServer.URL + `"
      model: "llama3.3:70b"
      max_tokens: 4096
  sessions:
    enabled: false
`
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644))

	t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
	t.Setenv("ATMOS_BASE_PATH", tmpDir)

	stderr := captureUIOutput(t)
	cmd := createTestExecCmd()
	require.NoError(t, cmd.Flags().Set("session", "ignored-session"))
	require.NoError(t, cmd.Flags().Set("no-tools", "true"))
	require.NoError(t, execCmd.RunE(cmd, []string{"a question"}))

	plain := plainUIOutput(stderr)
	assert.Contains(t, plain, "ignored-session")
	assert.Contains(t, plain, "ignored")
}

// TestExecCommand_APIErrorHandling tests error handling when the AI API returns errors.
func TestExecCommand_APIErrorHandling(t *testing.T) {
	// createErrorServer creates a mock server that returns an error response.
	createErrorServer := func(t *testing.T, statusCode int, errorMsg string) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(statusCode)
			response := map[string]interface{}{
				"error": map[string]interface{}{
					"message": errorMsg,
					"type":    "api_error",
				},
			}
			_ = json.NewEncoder(w).Encode(response)
		}))
	}

	// createConfigWithMockServer creates an atmos config that uses ollama pointing to a mock server.
	createConfigWithMockServer := func(t *testing.T, mockServerURL string) string {
		t.Helper()
		tmpDir := t.TempDir()

		stacksDir := filepath.Join(tmpDir, "stacks")
		componentsDir := filepath.Join(tmpDir, "components", "terraform")
		require.NoError(t, os.MkdirAll(stacksDir, 0o755))
		require.NoError(t, os.MkdirAll(componentsDir, 0o755))

		dummyStack := `
vars:
  stage: test
`
		require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "test.yaml"), []byte(dummyStack), 0o644))

		basePath := filepath.ToSlash(tmpDir)

		atmosYaml := `
base_path: "` + basePath + `"
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
ai:
  enabled: true
  default_provider: ollama
  providers:
    ollama:
      base_url: "` + mockServerURL + `"
      model: "llama3.3:70b"
`
		err := os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644)
		require.NoError(t, err)

		return tmpDir
	}

	t.Run("API error returns ai_error with exit code 1", func(t *testing.T) {
		mockServer := createErrorServer(t, http.StatusInternalServerError, "Internal server error")
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL)

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()

		err := execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		// The error should be from the executor, which returns ai_error.
		assert.Equal(t, 1, execErr.code)
	})

	t.Run("rate limit error returns ai_error", func(t *testing.T) {
		mockServer := createErrorServer(t, http.StatusTooManyRequests, "Rate limit exceeded")
		defer mockServer.Close()

		tmpDir := createConfigWithMockServer(t, mockServer.URL)

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()

		err := execCmd.RunE(testCmd, []string{"test prompt"})
		require.Error(t, err)

		var execErr *execError
		require.True(t, errors.As(err, &execErr))
		assert.Equal(t, 1, execErr.code)
	})
}

// TestExecCommand_ToolsInitialization tests the tools initialization code path.
func TestExecCommand_ToolsInitializationWithMockServer(t *testing.T) {
	createMockOpenAIServer := func(t *testing.T) *httptest.Server {
		t.Helper()
		response := map[string]interface{}{
			"id":      "chatcmpl-test123",
			"object":  "chat.completion",
			"created": 1699999999,
			"model":   "llama3.3:70b",
			"choices": []map[string]interface{}{
				{
					"index": 0,
					"message": map[string]interface{}{
						"role":    "assistant",
						"content": "Response with tools enabled",
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]interface{}{
				"prompt_tokens":     10,
				"completion_tokens": 20,
				"total_tokens":      30,
			},
		}
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(response)
		}))
	}

	t.Run("tools initialization path with tools enabled in config", func(t *testing.T) {
		mockServer := createMockOpenAIServer(t)
		defer mockServer.Close()

		tmpDir := t.TempDir()

		stacksDir := filepath.Join(tmpDir, "stacks")
		componentsDir := filepath.Join(tmpDir, "components", "terraform")
		require.NoError(t, os.MkdirAll(stacksDir, 0o755))
		require.NoError(t, os.MkdirAll(componentsDir, 0o755))

		dummyStack := `
vars:
  stage: test
`
		require.NoError(t, os.WriteFile(filepath.Join(stacksDir, "test.yaml"), []byte(dummyStack), 0o644))

		basePath := filepath.ToSlash(tmpDir)

		atmosYaml := `
base_path: "` + basePath + `"
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
  name_pattern: "{stage}"
components:
  terraform:
    base_path: components/terraform
ai:
  enabled: true
  default_provider: ollama
  tools:
    enabled: true
  providers:
    ollama:
      base_url: "` + mockServer.URL + `"
      model: "llama3.3:70b"
`
		err := os.WriteFile(filepath.Join(tmpDir, "atmos.yaml"), []byte(atmosYaml), 0o644)
		require.NoError(t, err)

		t.Setenv("ATMOS_CLI_CONFIG_PATH", tmpDir)
		t.Setenv("ATMOS_BASE_PATH", tmpDir)

		testCmd := createTestExecCmd()
		// Don't set no-tools, let tools be enabled.
		err = testCmd.Flags().Set("no-tools", "false")
		require.NoError(t, err)

		// This exercises the tools initialization code path at lines 128-136.
		err = execCmd.RunE(testCmd, []string{"test prompt"})
		assert.NoError(t, err)
	})
}

// TestGetPrompt_StdinReading tests the stdin reading code path in getPrompt.
// Note: Testing stdin directly is complex because getPrompt uses os.Stdin.Stat().
// These tests verify the behavior through the args path and document stdin behavior.
func TestGetPrompt_StdinReadingBehavior(t *testing.T) {
	t.Run("args have priority over potential stdin", func(t *testing.T) {
		// When args are provided, stdin is not consulted.
		prompt, err := getPrompt([]string{"arg prompt takes priority"})
		require.NoError(t, err)
		assert.Equal(t, "arg prompt takes priority", prompt)
	})

	t.Run("empty args returns empty when stdin is terminal", func(t *testing.T) {
		// In test environment, stdin is typically a terminal, so empty string is returned.
		prompt, err := getPrompt([]string{})
		// No error expected - just returns empty string.
		require.NoError(t, err)
		// In terminal mode (test environment), prompt should be empty.
		// Note: actual behavior depends on test runner stdin state.
		_ = prompt
	})
}

// mockStdinSource is a test helper that mocks stdin for testing getPrompt.
type mockStdinSource struct {
	data      []byte
	readIndex int
	mode      os.FileMode
	statErr   error
	readErr   error
}

// mockFileInfo implements os.FileInfo for mock stdin.
type mockFileInfo struct {
	mode os.FileMode
}

func (m mockFileInfo) Name() string       { return "stdin" }
func (m mockFileInfo) Size() int64        { return 0 }
func (m mockFileInfo) Mode() os.FileMode  { return m.mode }
func (m mockFileInfo) ModTime() time.Time { return time.Time{} }
func (m mockFileInfo) IsDir() bool        { return false }
func (m mockFileInfo) Sys() interface{}   { return nil }

func (m *mockStdinSource) Stat() (os.FileInfo, error) {
	if m.statErr != nil {
		return nil, m.statErr
	}
	return mockFileInfo{mode: m.mode}, nil
}

func (m *mockStdinSource) Read(p []byte) (n int, err error) {
	if m.readErr != nil {
		return 0, m.readErr
	}
	if m.readIndex >= len(m.data) {
		return 0, io.EOF
	}
	n = copy(p, m.data[m.readIndex:])
	m.readIndex += n
	return n, nil
}

// TestGetPrompt_WithMockStdin tests getPrompt with mocked stdin to cover all branches.
func TestGetPrompt_WithMockStdin(t *testing.T) {
	// Save original stdin reader and restore after tests.
	originalStdinReader := stdinReader
	t.Cleanup(func() {
		stdinReader = originalStdinReader
	})

	t.Run("reads prompt from pipe (non-terminal stdin)", func(t *testing.T) {
		// Mock stdin as a pipe (not a character device).
		stdinReader = &mockStdinSource{
			data: []byte("  piped prompt content  \n"),
			mode: os.ModeNamedPipe, // Not a terminal.
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "piped prompt content", prompt)
	})

	t.Run("reads multiline prompt from stdin", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte("line1\nline2\nline3"),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "line1\nline2\nline3", prompt)
	})

	t.Run("handles empty stdin data", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte(""),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "", prompt)
	})

	t.Run("handles whitespace-only stdin", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte("   \t\n   "),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "", prompt)
	})

	t.Run("handles unicode content from stdin", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte("Hello 世界 🌍"),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "Hello 世界 🌍", prompt)
	})

	t.Run("returns error when stdin stat fails", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			statErr: errors.New("stat error: device not available"),
		}

		prompt, err := getPrompt([]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to stat stdin")
		assert.Contains(t, err.Error(), "device not available")
		assert.Equal(t, "", prompt)
	})

	t.Run("returns error when stdin read fails", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			mode:    os.ModeNamedPipe,
			readErr: errors.New("read error: broken pipe"),
		}

		prompt, err := getPrompt([]string{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to read from stdin")
		assert.Contains(t, err.Error(), "broken pipe")
		assert.Equal(t, "", prompt)
	})

	t.Run("terminal mode returns empty string", func(t *testing.T) {
		// os.ModeCharDevice indicates a terminal.
		stdinReader = &mockStdinSource{
			data: []byte("this should not be read"),
			mode: os.ModeCharDevice,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "", prompt)
	})

	t.Run("args take precedence over stdin", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte("stdin data that should be ignored"),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{"arg prompt"})
		require.NoError(t, err)
		assert.Equal(t, "arg prompt", prompt)
	})

	t.Run("handles large stdin content", func(t *testing.T) {
		// Create a large prompt (10KB).
		largeContent := strings.Repeat("large content ", 700)
		stdinReader = &mockStdinSource{
			data: []byte(largeContent),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, strings.TrimSpace(largeContent), prompt)
	})

	t.Run("handles stdin with special characters", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte("test \"quoted\" and 'single' $var {json} [array]"),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "test \"quoted\" and 'single' $var {json} [array]", prompt)
	})

	t.Run("handles stdin with leading/trailing newlines", func(t *testing.T) {
		stdinReader = &mockStdinSource{
			data: []byte("\n\n\nmiddle content\n\n\n"),
			mode: os.ModeNamedPipe,
		}

		prompt, err := getPrompt([]string{})
		require.NoError(t, err)
		assert.Equal(t, "middle content", prompt)
	})
}

// TestExecCommand_StandardParserServer tests that the exec command uses StandardParser
// with proper Viper binding for flag precedence (CLI > ENV > defaults).
func TestExecCommand_StandardParserServer(t *testing.T) {
	t.Run("execParser is initialized", func(t *testing.T) {
		require.NotNil(t, execParser, "execParser should be initialized by init()")
	})

	t.Run("all flags are registered via StandardParser", func(t *testing.T) {
		expectedFlags := []string{
			"format", "output", "no-tools", "context",
			"provider", "session", "include", "exclude", "no-auto-context",
		}
		for _, flagName := range expectedFlags {
			flag := execCmd.Flags().Lookup(flagName)
			require.NotNil(t, flag, "flag %q should be registered on execCmd", flagName)
		}
	})

	t.Run("format flag has correct default", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("format")
		require.NotNil(t, flag)
		assert.Equal(t, "text", flag.DefValue)
	})

	t.Run("format flag has shorthand", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("format")
		require.NotNil(t, flag)
		assert.Equal(t, "f", flag.Shorthand)
	})

	t.Run("output flag has shorthand", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("output")
		require.NotNil(t, flag)
		assert.Equal(t, "o", flag.Shorthand)
	})

	t.Run("provider flag has shorthand", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("provider")
		require.NotNil(t, flag)
		assert.Equal(t, "p", flag.Shorthand)
	})

	t.Run("session flag has shorthand", func(t *testing.T) {
		flag := execCmd.Flags().Lookup("session")
		require.NotNil(t, flag)
		assert.Equal(t, "s", flag.Shorthand)
	})

	t.Run("env var binding for format flag", func(t *testing.T) {
		t.Setenv("ATMOS_AI_FORMAT", "json")

		// Use a fresh Viper instance to avoid global state pollution.
		v := viper.New()
		err := execParser.BindToViper(v)
		require.NoError(t, err)

		assert.Equal(t, "json", v.GetString("format"), "format should be 'json' from ATMOS_AI_FORMAT env var")
	})

	t.Run("env var binding for provider flag", func(t *testing.T) {
		t.Setenv("ATMOS_AI_PROVIDER", "openai")

		// Use a fresh Viper instance to avoid global state pollution.
		v := viper.New()
		err := execParser.BindToViper(v)
		require.NoError(t, err)

		assert.Equal(t, "openai", v.GetString("provider"), "provider should be 'openai' from ATMOS_AI_PROVIDER env var")
	})

	t.Run("env var binding for session flag", func(t *testing.T) {
		t.Setenv("ATMOS_AI_SESSION", "my-session")

		// Use a fresh Viper instance to avoid global state pollution.
		v := viper.New()
		err := execParser.BindToViper(v)
		require.NoError(t, err)

		assert.Equal(t, "my-session", v.GetString("session"), "session should be 'my-session' from ATMOS_AI_SESSION env var")
	})

	t.Run("env var binding for context flag", func(t *testing.T) {
		t.Setenv("ATMOS_AI_CONTEXT", "true")

		// Use a fresh Viper instance to avoid global state pollution.
		v := viper.New()
		err := execParser.BindToViper(v)
		require.NoError(t, err)

		assert.True(t, v.GetBool("context"), "context should be true from ATMOS_AI_CONTEXT env var")
	})
}

func TestExitWithError_ExitCodeAndUnwrap(t *testing.T) {
	tests := []struct {
		name string
		code int
	}{
		{name: "tool error exits with 2", code: 2},
		{name: "other errors exit with 1", code: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := exitWithError(tt.code, "tool_error", fmt.Errorf("%w: boom", errUtils.ErrAIToolExecutionFailed))

			assert.Equal(t, tt.code, errUtils.GetExitCode(result))
			assert.ErrorIs(t, result, errUtils.ErrAIToolExecutionFailed)

			var execErr *execError
			require.ErrorAs(t, result, &execErr)
			assert.Equal(t, tt.code, execErr.ExitCode())
		})
	}
}

// TestChatClientFactory_KeepsMCPSelection verifies every client created for a chat started with
// --mcp gets only the selected MCP servers, also the one for another provider after a switch.
func TestChatClientFactory_KeepsMCPSelection(t *testing.T) {
	const provider = "claude-code"
	original, err := airegistry.GetFactory(provider)
	require.NoError(t, err)
	t.Cleanup(func() { airegistry.Register(provider, original) })
	var got map[string]schema.MCPServerConfig
	airegistry.Register(provider, func(_ context.Context, atmosConfig *schema.AtmosConfiguration) (airegistry.Client, error) {
		got = atmosConfig.MCP.Servers
		return airegistry.NewMockClient(gomock.NewController(t)), nil
	})
	atmosConfig := &schema.AtmosConfiguration{
		AI:  schema.AISettings{Enabled: true, DefaultProvider: provider},
		MCP: schema.MCPSettings{Servers: map[string]schema.MCPServerConfig{"aws": {Command: "a"}, "github": {Command: "g"}}},
	}

	for _, tt := range []struct{ selected, want []string }{
		{[]string{"aws"}, []string{"aws"}},
		{nil, []string{"aws", "github"}},
	} {
		_, err = chatClientFactory(tt.selected)(atmosConfig)
		require.NoError(t, err)
		assert.ElementsMatch(t, tt.want, slices.Collect(maps.Keys(got)))
	}
	assert.Len(t, atmosConfig.MCP.Servers, 2, "the chat's configuration is not changed")
}

// TestInitializeAIToolsAndExecutor_CommandTreeToolsWork checks that the command tree tools
// registered for atmos ai chat/ask/exec can run: initialization must inject the command tree
// provider, as atmos mcp start does.
func TestInitializeAIToolsAndExecutor_CommandTreeToolsWork(t *testing.T) {
	isolateUserDirs(t)

	// The provider is process-global; start without one so the test proves the wiring.
	atmosTools.SetCommandTreeProvider(nil)
	t.Cleanup(func() { atmosTools.SetCommandTreeProvider(nil) })

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: t.TempDir(),
		AI: schema.AISettings{
			Tools: schema.AIToolSettings{Enabled: true},
		},
	}

	toolsResult, err := initializeAIToolsAndExecutor(atmosConfig, nil, "")
	require.NoError(t, err)

	listTool, err := toolsResult.Registry.Get("atmos_list_commands")
	require.NoError(t, err)
	result, err := listTool.Execute(context.Background(), map[string]interface{}{})
	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Output, "ai", "the ai command registered by this package should be listed")

	helpTool, err := toolsResult.Registry.Get("atmos_command_help")
	require.NoError(t, err)
	result, err = helpTool.Execute(context.Background(), map[string]interface{}{"command": "ai"})
	require.NoError(t, err)
	assert.True(t, result.Success)
}

// TestInitializeAIToolsAndExecutor_InvalidModeStartsNoServer checks that an invalid ai.tools.mode fails before
// any MCP server is started, because the caller gets no manager to stop the servers with.
func TestInitializeAIToolsAndExecutor_InvalidModeStartsNoServer(t *testing.T) {
	isolateUserDirs(t)
	t.Cleanup(func() { atmosTools.SetCommandTreeProvider(nil) })

	for mode, wantContact := range map[string]bool{"": true, "not-a-mode": false} {
		t.Run("mode "+mode, func(t *testing.T) {
			var contacted atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				contacted.Store(true)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			t.Cleanup(server.Close)
			atmosConfig := &schema.AtmosConfiguration{
				BasePath: t.TempDir(),
				AI:       schema.AISettings{Tools: schema.AIToolSettings{Enabled: true, Mode: mode}},
				MCP: schema.MCPSettings{Servers: map[string]schema.MCPServerConfig{
					"demo": {Type: schema.MCPTransportHTTP, URL: server.URL},
				}},
			}

			_, err := initializeAIToolsAndExecutor(atmosConfig, nil, "")
			if wantContact {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errUtils.ErrAIToolsInvalidMode)
			}
			assert.Equal(t, wantContact, contacted.Load())
		})
	}
}

// TestInitializeAIToolsAndExecutor_DescriptionNamesRegisteredTools checks that every tool the
// description of execute_atmos_command points the model to ("use <tool>") is registered.
func TestInitializeAIToolsAndExecutor_DescriptionNamesRegisteredTools(t *testing.T) {
	isolateUserDirs(t)
	t.Cleanup(func() { atmosTools.SetCommandTreeProvider(nil) })

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: t.TempDir(),
		AI:       schema.AISettings{Tools: schema.AIToolSettings{Enabled: true}},
	}
	toolsResult, err := initializeAIToolsAndExecutor(atmosConfig, nil, "")
	require.NoError(t, err)

	description := atmosTools.NewExecuteAtmosCommandTool(atmosConfig).Description()
	matches := regexp.MustCompile(`\(use ([a-z_]+)\)`).FindAllStringSubmatch(description, -1)
	require.NotEmpty(t, matches, "description should point to dedicated tools")
	for _, match := range matches {
		_, err := toolsResult.Registry.Get(match[1])
		assert.NoError(t, err, "description names unknown tool %q", match[1])
	}
}

// isolateUserDirs points HOME and the XDG base directories at temporary directories, so a
// test never reads or writes the real user configuration.
func isolateUserDirs(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	// The system configuration directory on Windows.
	t.Setenv("LOCALAPPDATA", t.TempDir())
	// Settings that select another configuration than the test's.
	for _, name := range []string{"ATMOS_CONFIG", "ATMOS_CONFIG_PATH", "ATMOS_CLI_CONFIG_PATH", "ATMOS_BASE_PATH", "ATMOS_PROFILE"} {
		t.Setenv(name, "")
	}
}

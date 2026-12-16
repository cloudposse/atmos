package cmd

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"

	terraformcmd "github.com/cloudposse/atmos/cmd/terraform"
	"github.com/cloudposse/atmos/pkg/ansi"
	"github.com/cloudposse/atmos/pkg/component/provideroptions"
	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui/markdown"
)

func TestIsCommandAvailable(t *testing.T) {
	t.Run("available command", func(t *testing.T) {
		cmd := &cobra.Command{
			Use:    "test",
			Hidden: false,
			Run:    func(cmd *cobra.Command, args []string) {}, // Need Run function to be available.
		}
		if !isCommandAvailable(cmd) {
			t.Error("Expected available command to be available")
		}
	})

	t.Run("hidden command", func(t *testing.T) {
		cmd := &cobra.Command{
			Use:    "hidden",
			Hidden: true,
			Run:    func(cmd *cobra.Command, args []string) {},
		}
		if isCommandAvailable(cmd) {
			t.Error("Expected hidden command to be unavailable")
		}
	})

	t.Run("help command is always available", func(t *testing.T) {
		cmd := &cobra.Command{
			Use:    "help",
			Hidden: true,
			Run:    func(cmd *cobra.Command, args []string) {},
		}
		if !isCommandAvailable(cmd) {
			t.Error("Expected help command to always be available")
		}
	})
}

func TestCalculateCommandWidth(t *testing.T) {
	tests := []struct {
		name          string
		cmdName       string
		hasSubcommand bool
		expected      int
	}{
		{
			name:          "simple command",
			cmdName:       "test",
			hasSubcommand: false,
			expected:      4,
		},
		{
			name:          "command with subcommands",
			cmdName:       "terraform",
			hasSubcommand: true,
			expected:      19, // "terraform" (9) + " [command]" (10)
		},
		{
			name:          "short command",
			cmdName:       "ls",
			hasSubcommand: false,
			expected:      2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{
				Use: tt.cmdName,
			}
			if tt.hasSubcommand {
				subCmd := &cobra.Command{
					Use: "subcommand",
					Run: func(cmd *cobra.Command, args []string) {}, // Make subcommand available.
				}
				cmd.AddCommand(subCmd)
			}
			result := calculateCommandWidth(cmd, false)
			if result != tt.expected {
				t.Errorf("calculateCommandWidth() = %d, want %d", result, tt.expected)
			}
		})
	}
}

func TestCalculateMaxCommandWidth(t *testing.T) {
	t.Run("empty list", func(t *testing.T) {
		result := calculateMaxCommandWidth([]*cobra.Command{}, false, false)
		if result != 0 {
			t.Errorf("Expected 0 for empty list, got %d", result)
		}
	})

	t.Run("single command", func(t *testing.T) {
		commands := []*cobra.Command{
			{Use: "test", Run: func(cmd *cobra.Command, args []string) {}},
		}
		result := calculateMaxCommandWidth(commands, false, false)
		if result != 4 {
			t.Errorf("Expected 4, got %d", result)
		}
	})

	t.Run("multiple commands with varying lengths", func(t *testing.T) {
		commands := []*cobra.Command{
			{Use: "short", Run: func(cmd *cobra.Command, args []string) {}},
			{Use: "muchlongercommandname", Run: func(cmd *cobra.Command, args []string) {}},
			{Use: "mid", Run: func(cmd *cobra.Command, args []string) {}},
		}
		result := calculateMaxCommandWidth(commands, false, false)
		expected := len("muchlongercommandname")
		if result != expected {
			t.Errorf("Expected %d, got %d", expected, result)
		}
	})

	t.Run("ignores hidden commands", func(t *testing.T) {
		commands := []*cobra.Command{
			{Use: "short", Run: func(cmd *cobra.Command, args []string) {}},
			{Use: "verylongbutthisishidden", Hidden: true, Run: func(cmd *cobra.Command, args []string) {}},
		}
		result := calculateMaxCommandWidth(commands, false, false)
		if result != 5 { // Length of "short".
			t.Errorf("Expected 5 (ignoring hidden), got %d", result)
		}
	})

	t.Run("filters by custom command bucket", func(t *testing.T) {
		commands := []*cobra.Command{
			{Use: "verylongbuiltin", Run: func(cmd *cobra.Command, args []string) {}},
			{Use: "custom", Annotations: map[string]string{annotationCustomCommand: annotationValueTrue}, Run: func(cmd *cobra.Command, args []string) {}},
		}
		result := calculateMaxCommandWidth(commands, false, true)
		if result != len("custom") {
			t.Errorf("Expected custom command width, got %d", result)
		}
	})
}

func TestCreateHelpStyles(t *testing.T) {
	t.Run("creates non-nil styles", func(t *testing.T) {
		renderer := lipgloss.NewRenderer(os.Stdout)
		styles := createHelpStyles(renderer)

		// Check that all styles are initialized (non-zero values).
		if styles.heading.String() == "" && styles.commandName.String() == "" {
			// Styles might be zero-value, just ensure no panic.
			t.Log("Styles created successfully")
		}
	})
}

func TestRenderMarkdownDescription(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		contains string
	}{
		{
			name:     "plain text unchanged",
			input:    "simple description",
			contains: "simple description",
		},
		{
			name:     "markdown with backticks",
			input:    "use `atmos version` to check version",
			contains: "atmos version",
		},
		{
			name:     "empty string",
			input:    "",
			contains: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := renderMarkdownDescription(tt.input)
			// Strip ANSI codes before checking text containment (Glamour wraps each word in styling,
			// e.g. when CI=true forces color output even without a real TTY).
			plainResult := ansi.Strip(result)
			if !strings.Contains(plainResult, tt.contains) {
				t.Errorf("Expected result to contain %q, got %q", tt.contains, result)
			}
		})
	}
}

func TestPrintLogoAndVersion(t *testing.T) {
	t.Run("prints logo and version to buffer", func(t *testing.T) {
		var buf bytes.Buffer
		renderer := lipgloss.NewRenderer(&buf)
		styles := createHelpStyles(renderer)

		// This function should not panic.
		printLogoAndVersion(&buf, &styles)

		output := buf.String()
		// The function uses PrintStyledTextToSpecifiedOutput which may or may not write to buffer
		// depending on terminal detection. Just ensure it doesn't panic.
		if len(output) > 0 {
			t.Logf("Output length: %d", len(output))
		}
	})
}

func TestPrintDescription(t *testing.T) {
	tests := []struct {
		name        string
		short       string
		long        string
		shouldPrint bool
	}{
		{
			name:        "with short description",
			short:       "Short description",
			long:        "",
			shouldPrint: true,
		},
		{
			name:        "with long description",
			short:       "",
			long:        "Long description here",
			shouldPrint: true,
		},
		{
			name:        "prefers long over short",
			short:       "Short",
			long:        "Long",
			shouldPrint: true,
		},
		{
			name:        "no description",
			short:       "",
			long:        "",
			shouldPrint: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:   "test",
				Short: tt.short,
				Long:  tt.long,
			}

			printDescription(&buf, cmd, &styles)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected description to be printed")
			}
			if tt.shouldPrint {
				expected := tt.long
				if expected == "" {
					expected = tt.short
				}
				// Strip ANSI codes before checking text containment (Glamour wraps each word in styling,
				// e.g. when CI=true forces color output even without a real TTY).
				if !strings.Contains(ansi.Strip(output), expected) {
					t.Errorf("Expected output to contain %q", expected)
				}
			}
		})
	}
}

func TestPrintUsageSection(t *testing.T) {
	t.Run("prints usage for command", func(t *testing.T) {
		var buf bytes.Buffer
		renderer := lipgloss.NewRenderer(&buf)
		styles := createHelpStyles(renderer)

		cmd := &cobra.Command{
			Use: "test [flags] <args>",
		}

		printUsageSection(&buf, cmd, renderer, &styles)

		output := buf.String()
		if !strings.Contains(output, "USAGE") && !strings.Contains(output, "test") {
			t.Error("Expected output to contain usage information")
		}
	})
}

func TestPrintAliases(t *testing.T) {
	tests := []struct {
		name        string
		aliases     []string
		shouldPrint bool
	}{
		{
			name:        "with aliases",
			aliases:     []string{"t", "tst"},
			shouldPrint: true,
		},
		{
			name:        "no aliases",
			aliases:     []string{},
			shouldPrint: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:     "test",
				Aliases: tt.aliases,
			}

			printAliases(&buf, cmd, &styles)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected aliases to be printed")
			}
			if tt.shouldPrint {
				for _, alias := range tt.aliases {
					if !strings.Contains(output, alias) {
						t.Errorf("Expected output to contain alias %q", alias)
					}
				}
			}
		})
	}
}

func TestPrintExamples(t *testing.T) {
	tests := []struct {
		name        string
		example     string
		shouldPrint bool
	}{
		{
			name:        "with examples",
			example:     "atmos version\natmos help",
			shouldPrint: true,
		},
		{
			name:        "no examples",
			example:     "",
			shouldPrint: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:     "test",
				Example: tt.example,
			}

			printExamples(&buf, cmd, renderer, &styles)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected examples to be printed")
			}
			if tt.shouldPrint && !strings.Contains(output, "EXAMPLE") {
				t.Log("Output:", output)
			}
		})
	}
}

func TestApplyColoredHelpTemplate(t *testing.T) {
	t.Run("applies help template without panic", func(t *testing.T) {
		cmd := &cobra.Command{
			Use:   "test",
			Short: "Test command",
			Run:   func(cmd *cobra.Command, args []string) {},
		}

		// Clear environment to avoid test contamination.
		t.Setenv("NO_COLOR", "")
		t.Setenv("FORCE_COLOR", "")

		// This should not panic.
		applyColoredHelpTemplate(cmd)

		// Verify help template was set.
		if cmd.HelpTemplate() == "" {
			t.Error("Expected help template to be set")
		}
	})
}

func TestPrintFooter(t *testing.T) {
	t.Run("prints footer message", func(t *testing.T) {
		var buf bytes.Buffer
		renderer := lipgloss.NewRenderer(&buf)
		styles := createHelpStyles(renderer)

		cmd := &cobra.Command{
			Use: "test",
		}

		printFooter(&buf, cmd, &styles)

		output := buf.String()
		// Footer should contain "help" message.
		if !strings.Contains(output, "help") && !strings.Contains(output, "--help") {
			t.Log("Output:", output)
		}
	})
}

func TestPrintSubcommandAliases(t *testing.T) {
	tests := []struct {
		name        string
		subcommands []*cobra.Command
		shouldPrint bool
		contains    []string
	}{
		{
			name: "subcommands with aliases",
			subcommands: []*cobra.Command{
				{Use: "apply", Aliases: []string{"a"}, Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "destroy", Aliases: []string{"d", "del"}, Short: "Destroy resources", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			// "destroy" registers two aliases -- both must be listed, not just
			// the first ("d"), otherwise "del" is silently undiscoverable via
			// --help even though it works when invoked directly.
			contains: []string{"SUBCOMMAND ALIASES", "a", "d", "del", "Alias of"},
		},
		{
			name: "subcommands without aliases",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "destroy", Short: "Destroy resources", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: false,
			contains:    []string{},
		},
		{
			name: "mixed - some with aliases, some without",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "destroy", Aliases: []string{"d"}, Short: "Destroy resources", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"SUBCOMMAND ALIASES", "d"},
		},
		{
			name:        "no subcommands",
			subcommands: []*cobra.Command{},
			shouldPrint: false,
			contains:    []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:   "test",
				Short: "Test command",
			}

			for _, subcmd := range tt.subcommands {
				cmd.AddCommand(subcmd)
			}

			ctx := &helpRenderContext{
				writer: &buf,
				styles: &styles,
			}

			printSubcommandAliases(ctx, cmd)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected subcommand aliases to be printed")
			}
			if !tt.shouldPrint && output != "" {
				t.Errorf("Expected no output, got: %q", output)
			}

			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestPrintConfigAliases(t *testing.T) {
	tests := []struct {
		name        string
		subcommands []*cobra.Command
		shouldPrint bool
		contains    []string
	}{
		{
			name: "with config aliases",
			subcommands: []*cobra.Command{
				{
					Use:   "tp",
					Short: "alias for `terraform plan`",
					Annotations: map[string]string{
						"configAlias": "terraform plan",
					},
					Run: func(cmd *cobra.Command, args []string) {},
				},
				{
					Use:   "ta",
					Short: "alias for `terraform apply`",
					Annotations: map[string]string{
						"configAlias": "terraform apply",
					},
					Run: func(cmd *cobra.Command, args []string) {},
				},
			},
			shouldPrint: true,
			contains:    []string{"ALIASES", "tp", "ta", "alias for"},
		},
		{
			name: "no config aliases",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "destroy", Short: "Destroy resources", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: false,
			contains:    []string{},
		},
		{
			name: "mixed - some with config aliases, some without",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{
					Use:   "tp",
					Short: "alias for `terraform plan`",
					Annotations: map[string]string{
						"configAlias": "terraform plan",
					},
					Run: func(cmd *cobra.Command, args []string) {},
				},
			},
			shouldPrint: true,
			contains:    []string{"ALIASES", "tp"},
		},
		{
			name:        "no subcommands",
			subcommands: []*cobra.Command{},
			shouldPrint: false,
			contains:    []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:   "test",
				Short: "Test command",
			}

			for _, subcmd := range tt.subcommands {
				cmd.AddCommand(subcmd)
			}

			ctx := &helpRenderContext{
				writer: &buf,
				styles: &styles,
			}

			printConfigAliases(ctx, cmd)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected config aliases to be printed")
			}
			if !tt.shouldPrint && output != "" {
				t.Errorf("Expected no output, got: %q", output)
			}

			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestIsConfigAlias(t *testing.T) {
	tests := []struct {
		name     string
		cmd      *cobra.Command
		expected bool
	}{
		{
			name: "command with configAlias annotation",
			cmd: &cobra.Command{
				Use: "tp",
				Annotations: map[string]string{
					"configAlias": "terraform plan",
				},
			},
			expected: true,
		},
		{
			name: "command without annotations",
			cmd: &cobra.Command{
				Use: "apply",
			},
			expected: false,
		},
		{
			name: "command with different annotation",
			cmd: &cobra.Command{
				Use: "plan",
				Annotations: map[string]string{
					"nativeCommand": "true",
				},
			},
			expected: false,
		},
		{
			name: "command with nil annotations",
			cmd: &cobra.Command{
				Use:         "destroy",
				Annotations: nil,
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isConfigAlias(tt.cmd)
			if result != tt.expected {
				t.Errorf("isConfigAlias() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestIsCustomCommand(t *testing.T) {
	tests := []struct {
		name     string
		cmd      *cobra.Command
		expected bool
	}{
		{
			name: "command with custom command annotation",
			cmd: &cobra.Command{
				Use: "deploy",
				Annotations: map[string]string{
					annotationCustomCommand: annotationValueTrue,
				},
			},
			expected: true,
		},
		{
			name: "command without annotations",
			cmd: &cobra.Command{
				Use: "apply",
			},
			expected: false,
		},
		{
			name: "command with different annotation",
			cmd: &cobra.Command{
				Use: "tp",
				Annotations: map[string]string{
					annotationConfigAlias: "terraform plan",
				},
			},
			expected: false,
		},
		{
			name: "command with false custom command annotation",
			cmd: &cobra.Command{
				Use: "deploy",
				Annotations: map[string]string{
					annotationCustomCommand: "false",
				},
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isCustomCommand(tt.cmd)
			if result != tt.expected {
				t.Errorf("isCustomCommand() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestFormatCommandLine(t *testing.T) {
	tests := []struct {
		name     string
		cmd      *cobra.Command
		maxWidth int
		contains []string
	}{
		{
			name: "simple command",
			cmd: &cobra.Command{
				Use:   "apply",
				Short: "Apply changes to infrastructure",
			},
			maxWidth: 20,
			contains: []string{"apply", "Apply changes"},
		},
		{
			name: "command with subcommands",
			cmd: &cobra.Command{
				Use:   "terraform",
				Short: "Terraform commands",
			},
			maxWidth: 20,
			contains: []string{"terraform", "[command]", "Terraform commands"},
		},
		{
			name: "command with long description",
			cmd: &cobra.Command{
				Use:   "validate",
				Short: "Validate stack configuration files against JSON Schema and OPA policies to ensure correctness",
			},
			maxWidth: 15,
			contains: []string{"validate", "Validate stack"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			// Add subcommand if testing that case
			if strings.Contains(tt.name, "subcommands") {
				tt.cmd.AddCommand(&cobra.Command{Use: "plan", Run: func(cmd *cobra.Command, args []string) {}})
			}

			ctx := &helpRenderContext{
				writer: &buf,
				styles: &styles,
			}

			formatCommandLine(ctx, tt.cmd, tt.maxWidth, nil, false)

			output := buf.String()
			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestPrintAvailableCommands(t *testing.T) {
	tests := []struct {
		name        string
		subcommands []*cobra.Command
		shouldPrint bool
		contains    []string
		notContains []string
	}{
		{
			name: "with available subcommands",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "plan", Short: "Plan changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "destroy", Short: "Destroy resources", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"BUILT-IN COMMANDS", "apply", "plan", "destroy"},
			notContains: []string{"CUSTOM COMMANDS"},
		},
		{
			name: "with custom subcommands only",
			subcommands: []*cobra.Command{
				{Use: "deploy", Short: "Deploy service", Annotations: map[string]string{annotationCustomCommand: annotationValueTrue}, Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "release", Short: "Release service", Annotations: map[string]string{annotationCustomCommand: annotationValueTrue}, Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"CUSTOM COMMANDS", "deploy", "release"},
			notContains: []string{"BUILT-IN COMMANDS"},
		},
		{
			name: "with built-in and custom subcommands",
			subcommands: []*cobra.Command{
				{Use: "terraform", Short: "Execute Terraform commands", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "deploy", Short: "Deploy service", Annotations: map[string]string{annotationCustomCommand: annotationValueTrue}, Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"BUILT-IN COMMANDS", "terraform", "CUSTOM COMMANDS", "deploy"},
		},
		{
			name: "config aliases excluded from command sections",
			subcommands: []*cobra.Command{
				{Use: "terraform", Short: "Execute Terraform commands", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "deploy", Short: "Deploy service", Annotations: map[string]string{annotationCustomCommand: annotationValueTrue}, Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "tp", Short: "alias for `terraform plan`", Annotations: map[string]string{annotationConfigAlias: "terraform plan"}, Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"BUILT-IN COMMANDS", "terraform", "CUSTOM COMMANDS", "deploy"},
			notContains: []string{"tp", "alias for"},
		},
		{
			name: "with hidden commands",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "hidden", Short: "Hidden command", Hidden: true, Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"BUILT-IN COMMANDS", "apply"},
			notContains: []string{"CUSTOM COMMANDS", "hidden"},
		},
		{
			name:        "no subcommands",
			subcommands: []*cobra.Command{},
			shouldPrint: false,
			contains:    []string{},
		},
		{
			name: "only hidden commands",
			subcommands: []*cobra.Command{
				{Use: "hidden1", Short: "Hidden command 1", Hidden: true, Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "hidden2", Short: "Hidden command 2", Hidden: true, Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: false,
			contains:    []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:   "test",
				Short: "Test command",
			}

			for _, subcmd := range tt.subcommands {
				cmd.AddCommand(subcmd)
			}

			ctx := &helpRenderContext{
				writer: &buf,
				styles: &styles,
			}

			printAvailableCommands(ctx, cmd)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected available commands to be printed")
			}
			if !tt.shouldPrint && output != "" {
				t.Errorf("Expected no output, got: %q", output)
			}

			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
			for _, unexpected := range tt.notContains {
				if strings.Contains(output, unexpected) {
					t.Errorf("Expected output not to contain %q, got: %q", unexpected, output)
				}
			}
		})
	}
}

func TestPrintFlags(t *testing.T) {
	tests := []struct {
		name        string
		setupCmd    func(*cobra.Command)
		shouldPrint bool
		contains    []string
	}{
		{
			name: "with local flags",
			setupCmd: func(cmd *cobra.Command) {
				cmd.Flags().String("stack", "", "Stack name")
				cmd.Flags().Bool("verbose", false, "Verbose output")
			},
			shouldPrint: true,
			contains:    []string{"FLAGS", "--stack", "--verbose"},
		},
		{
			name: "with inherited flags",
			setupCmd: func(cmd *cobra.Command) {
				parent := &cobra.Command{Use: "parent"}
				parent.PersistentFlags().String("config", "", "Config file")
				cmd.Parent()
				parent.AddCommand(cmd)
			},
			shouldPrint: true,
			contains:    []string{"GLOBAL FLAGS", "--config"},
		},
		{
			name: "with both local and inherited flags",
			setupCmd: func(cmd *cobra.Command) {
				parent := &cobra.Command{Use: "parent"}
				parent.PersistentFlags().String("config", "", "Config file")
				cmd.Flags().String("stack", "", "Stack name")
				parent.AddCommand(cmd)
			},
			shouldPrint: true,
			contains:    []string{"FLAGS", "--stack", "GLOBAL FLAGS", "--config"},
		},
		{
			name: "no flags",
			setupCmd: func(cmd *cobra.Command) {
				// No flags added
			},
			shouldPrint: false,
			contains:    []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer

			cmd := &cobra.Command{
				Use:   "test",
				Short: "Test command",
				Run:   func(cmd *cobra.Command, args []string) {},
			}

			tt.setupCmd(cmd)

			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			printFlags(&buf, cmd, &schema.AtmosConfiguration{}, &styles)

			output := buf.String()
			if tt.shouldPrint && output == "" && len(tt.contains) > 0 {
				t.Error("Expected flags to be printed")
			}

			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestFormatCommandLineWithMarkdownRenderer(t *testing.T) {
	tests := []struct {
		name     string
		cmd      *cobra.Command
		maxWidth int
		contains []string
	}{
		{
			name: "simple command with markdown renderer",
			cmd: &cobra.Command{
				Use:   "apply",
				Short: "Apply changes to infrastructure",
			},
			maxWidth: 20,
			contains: []string{"apply", "Apply changes"},
		},
		{
			name: "command with markdown in description",
			cmd: &cobra.Command{
				Use:   "validate",
				Short: "Validate `stack` configuration files",
			},
			maxWidth: 20,
			contains: []string{"validate", "Validate"},
		},
		{
			name: "command with bold markdown",
			cmd: &cobra.Command{
				Use:   "plan",
				Short: "Plan **infrastructure** changes",
			},
			maxWidth: 15,
			contains: []string{"plan", "Plan"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			ctx := &helpRenderContext{
				writer: &buf,
				styles: &styles,
			}

			// Create a markdown renderer.
			atmosConfig := schema.AtmosConfiguration{}
			mdRenderer, err := markdown.NewTerminalMarkdownRenderer(atmosConfig)
			if err != nil {
				t.Fatalf("Failed to create markdown renderer: %v", err)
			}

			formatCommandLine(ctx, tt.cmd, tt.maxWidth, mdRenderer, false)

			output := buf.String()
			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestPrintAvailableCommandsWithAtmosConfig(t *testing.T) {
	tests := []struct {
		name        string
		subcommands []*cobra.Command
		shouldPrint bool
		contains    []string
	}{
		{
			name: "with available subcommands and atmosConfig",
			subcommands: []*cobra.Command{
				{Use: "apply", Short: "Apply changes", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "plan", Short: "Plan changes", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"BUILT-IN COMMANDS", "apply", "plan"},
		},
		{
			name: "with markdown in command descriptions",
			subcommands: []*cobra.Command{
				{Use: "validate", Short: "Validate `stack` files", Run: func(cmd *cobra.Command, args []string) {}},
				{Use: "describe", Short: "Describe **components**", Run: func(cmd *cobra.Command, args []string) {}},
			},
			shouldPrint: true,
			contains:    []string{"BUILT-IN COMMANDS", "validate", "describe"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{
				Use:   "test",
				Short: "Test command",
			}

			for _, subcmd := range tt.subcommands {
				cmd.AddCommand(subcmd)
			}

			// Create context with atmosConfig to trigger markdown renderer creation.
			atmosConfig := &schema.AtmosConfiguration{}
			ctx := &helpRenderContext{
				writer:      &buf,
				styles:      &styles,
				atmosConfig: atmosConfig,
			}

			printAvailableCommands(ctx, cmd)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected available commands to be printed")
			}

			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestFindProviderName(t *testing.T) {
	tests := []struct {
		name     string
		setup    func() *cobra.Command
		expected string
	}{
		{
			name: "root command returns empty",
			setup: func() *cobra.Command {
				return &cobra.Command{Use: "root"}
			},
			expected: "",
		},
		{
			name: "direct child of root returns its name",
			setup: func() *cobra.Command {
				root := &cobra.Command{Use: "atmos"}
				terraform := &cobra.Command{Use: "terraform"}
				root.AddCommand(terraform)
				return terraform
			},
			expected: "terraform",
		},
		{
			name: "nested command returns parent name",
			setup: func() *cobra.Command {
				root := &cobra.Command{Use: "atmos"}
				terraform := &cobra.Command{Use: "terraform"}
				apply := &cobra.Command{Use: "apply"}
				root.AddCommand(terraform)
				terraform.AddCommand(apply)
				return apply
			},
			expected: "terraform",
		},
		{
			name: "deeply nested command",
			setup: func() *cobra.Command {
				root := &cobra.Command{Use: "atmos"}
				terraform := &cobra.Command{Use: "terraform"}
				backend := &cobra.Command{Use: "backend"}
				generate := &cobra.Command{Use: "generate"}
				root.AddCommand(terraform)
				terraform.AddCommand(backend)
				backend.AddCommand(generate)
				return generate
			},
			expected: "terraform",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := tt.setup()
			result := findProviderName(cmd)
			if result != tt.expected {
				t.Errorf("findProviderName() = %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestRenderCompatFlags(t *testing.T) {
	tests := []struct {
		name     string
		flags    map[string]compat.CompatibilityFlag
		contains []string
	}{
		{
			name: "single flag",
			flags: map[string]compat.CompatibilityFlag{
				"-auto-approve": {Description: "Automatically approve"},
			},
			contains: []string{"-auto-approve", "Automatically approve"},
		},
		{
			name: "multiple flags sorted",
			flags: map[string]compat.CompatibilityFlag{
				"-var":      {Description: "Set a variable"},
				"-auto":     {Description: "Auto approve"},
				"-no-color": {Description: "Disable color"},
			},
			contains: []string{"-auto", "-no-color", "-var"},
		},
		{
			name:     "empty flags",
			flags:    map[string]compat.CompatibilityFlag{},
			contains: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			renderCompatFlags(&buf, tt.flags, &styles.flagName, &styles.flagName, &styles.flagDesc)

			output := buf.String()
			for _, expected := range tt.contains {
				if !strings.Contains(output, expected) {
					t.Errorf("Expected output to contain %q, got: %q", expected, output)
				}
			}
		})
	}
}

func TestPrintCompatibilityFlags(t *testing.T) {
	tests := []struct {
		name        string
		setup       func() *cobra.Command
		shouldPrint bool
	}{
		{
			name: "no parent returns early",
			setup: func() *cobra.Command {
				return &cobra.Command{Use: "standalone"}
			},
			shouldPrint: false,
		},
		{
			name: "non-terraform parent returns early",
			setup: func() *cobra.Command {
				root := &cobra.Command{Use: "atmos"}
				other := &cobra.Command{Use: "other"}
				child := &cobra.Command{Use: "child"}
				root.AddCommand(other)
				other.AddCommand(child)
				return child
			},
			shouldPrint: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := tt.setup()
			printCompatibilityFlags(&buf, cmd, &styles)

			output := buf.String()
			if tt.shouldPrint && output == "" {
				t.Error("Expected compatibility flags to be printed")
			}
			if !tt.shouldPrint && strings.Contains(output, "COMPATIBILITY FLAGS") {
				t.Error("Expected no compatibility flags to be printed")
			}
		})
	}
}

func TestPrintFooterWithSubcommands(t *testing.T) {
	tests := []struct {
		name        string
		hasSubcmds  bool
		shouldPrint bool
	}{
		{
			name:        "command with subcommands shows footer",
			hasSubcmds:  true,
			shouldPrint: true,
		},
		{
			name:        "command without subcommands shows no footer",
			hasSubcmds:  false,
			shouldPrint: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			renderer := lipgloss.NewRenderer(&buf)
			styles := createHelpStyles(renderer)

			cmd := &cobra.Command{Use: "test"}
			if tt.hasSubcmds {
				cmd.AddCommand(&cobra.Command{Use: "sub", Run: func(cmd *cobra.Command, args []string) {}})
			}

			printFooter(&buf, cmd, &styles)

			output := buf.String()
			hasFooter := strings.Contains(output, "--help")
			if tt.shouldPrint && !hasFooter {
				t.Error("Expected footer with help message")
			}
			if !tt.shouldPrint && len(output) > 0 {
				t.Errorf("Expected no footer, got: %q", output)
			}
		})
	}
}

func TestCalculateCommandWidthWithExperimental(t *testing.T) {
	tests := []struct {
		name               string
		cmdName            string
		isExperimental     bool
		parentExperimental bool
		hasSubcommand      bool
		expected           int
	}{
		{
			name:               "experimental command adds badge width",
			cmdName:            "test",
			isExperimental:     true,
			parentExperimental: false,
			hasSubcommand:      false,
			expected:           4 + 15, // "test" + " [EXPERIMENTAL]"
		},
		{
			name:               "experimental command with experimental parent",
			cmdName:            "test",
			isExperimental:     true,
			parentExperimental: true,
			hasSubcommand:      false,
			expected:           4, // "test" only - badge hidden when parent is experimental
		},
		{
			name:               "non-experimental command",
			cmdName:            "test",
			isExperimental:     false,
			parentExperimental: false,
			hasSubcommand:      false,
			expected:           4, // "test"
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: tt.cmdName}
			if tt.isExperimental {
				cmd.Annotations = map[string]string{annotationExperimental: annotationValueTrue}
			}
			if tt.hasSubcommand {
				cmd.AddCommand(&cobra.Command{Use: "sub", Run: func(cmd *cobra.Command, args []string) {}})
			}

			result := calculateCommandWidth(cmd, tt.parentExperimental)
			if result != tt.expected {
				t.Errorf("calculateCommandWidth() = %d, want %d", result, tt.expected)
			}
		})
	}
}

func TestGetExperimentalBadge(t *testing.T) {
	tests := []struct {
		name               string
		isExperimental     bool
		parentExperimental bool
		expectBadge        bool
	}{
		{
			name:               "experimental command returns badge",
			isExperimental:     true,
			parentExperimental: false,
			expectBadge:        true,
		},
		{
			name:               "experimental command with experimental parent returns no badge",
			isExperimental:     true,
			parentExperimental: true,
			expectBadge:        false,
		},
		{
			name:               "non-experimental command returns no badge",
			isExperimental:     false,
			parentExperimental: false,
			expectBadge:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: "test"}
			if tt.isExperimental {
				cmd.Annotations = map[string]string{annotationExperimental: annotationValueTrue}
			}

			styled, plain := getExperimentalBadge(cmd, tt.parentExperimental)
			if tt.expectBadge {
				if plain == "" {
					t.Error("Expected badge, got empty string")
				}
				if !strings.Contains(plain, "EXPERIMENTAL") {
					t.Errorf("Expected badge to contain EXPERIMENTAL, got: %q", plain)
				}
			} else if styled != "" || plain != "" {
				t.Errorf("Expected no badge, got styled=%q plain=%q", styled, plain)
			}
		})
	}
}

func TestPrintFlagsGroupsProviderFlagsUnderTheirProvider(t *testing.T) {
	root := &cobra.Command{Use: "terraform"}
	plan := &cobra.Command{Use: "plan", Run: func(*cobra.Command, []string) {}}
	plan.Flags().Bool("affected", false, "Plan the affected components")
	root.AddCommand(plan)
	options, err := provideroptions.Parse("tool", []any{
		map[string]any{"name": "level", "type": "string", "description": "Provider log level.", "commands": []any{"plan"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := provideroptions.Register(root, []provideroptions.Provider{{Section: "tool", Name: "tool", Mode: provideroptions.ModeNative, Options: options}}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	styles := createHelpStyles(lipgloss.NewRenderer(&buf))
	printFlags(&buf, plan, &schema.AtmosConfiguration{}, &styles)
	// Runners advertise color, and styling splits words with escape sequences; assert on the text.
	output := ansi.Strip(buf.String())

	flags, providerFlags, found := strings.Cut(output, "TOOL FLAGS")
	if !found {
		t.Fatalf("provider section missing: %q", output)
	}
	if !strings.Contains(flags, "--affected") || strings.Contains(flags, "--tool-level") {
		t.Errorf("Atmos flags and provider flags are not separated: %q", flags)
	}
	if !strings.Contains(providerFlags, "--tool-level") || !strings.Contains(providerFlags, "Provider log level.") {
		t.Errorf("provider section lacks its flag: %q", providerFlags)
	}
}

func TestRegisterProviderFlagsWithoutEnabledProvidersChangesNothing(t *testing.T) {
	flagNames := func() []string {
		var names []string
		plan().Flags().VisitAll(func(flag *pflag.Flag) { names = append(names, flag.Name) })
		return names
	}
	before := flagNames()
	for _, args := range [][]string{{"terraform", "plan"}, {"version"}, nil} {
		if err := terraformcmd.RegisterProviderFlags(&schema.AtmosConfiguration{}, args); err != nil {
			t.Errorf("args %v: %v", args, err)
		}
	}
	if !slices.Equal(flagNames(), before) {
		t.Error("registration without a provider changed the flags")
	}
}

// plan finds the terraform plan command in the real command tree.
func plan() *cobra.Command {
	command, _, _ := RootCmd.Find([]string{"terraform", "plan"})
	return command
}

func TestIsConfigFreeCommand(t *testing.T) {
	root := &cobra.Command{Use: "atmos"}
	doctor := &cobra.Command{Use: "doctor"}
	policy := &cobra.Command{Use: "policy"}
	policyTest := &cobra.Command{Use: "test"}
	terraform := &cobra.Command{Use: "terraform"}
	plan := &cobra.Command{Use: "plan"}
	root.AddCommand(doctor, policy, terraform)
	policy.AddCommand(policyTest)
	terraform.AddCommand(plan)

	assert.True(t, isConfigFreeCommand(doctor))
	assert.True(t, isConfigFreeCommand(policy))
	assert.True(t, isConfigFreeCommand(policyTest))
	assert.False(t, isConfigFreeCommand(terraform))
	assert.False(t, isConfigFreeCommand(plan))
	assert.False(t, isConfigFreeCommand(root))
}

// TestApplyColoredHelpTemplate_ConfigFreeCommandRendersHelp verifies that doctor and policy help
// render without loading the project configuration, keeping the built-in focused-help default,
// while other commands still load it.
func TestApplyColoredHelpTemplate_ConfigFreeCommandRendersHelp(t *testing.T) {
	tests := []struct {
		name       string
		command    string
		wantLoaded bool
	}{
		{name: "doctor skips configuration loading", command: "doctor", wantLoaded: false},
		{name: "policy skips configuration loading", command: "policy", wantLoaded: false},
		{name: "other commands load configuration", command: "terraform", wantLoaded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := atmosConfig
			atmosConfig = schema.AtmosConfiguration{}
			t.Cleanup(func() { atmosConfig = original })

			originalLoader := loadHelpCLIConfig
			t.Cleanup(func() { loadHelpCLIConfig = originalLoader })
			loaded := false
			loadHelpCLIConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) {
				loaded = true
				return schema.AtmosConfiguration{}, nil
			}

			root := &cobra.Command{Use: "atmos"}
			sub := &cobra.Command{Use: tt.command, Short: "Inspect configuration.", Run: func(*cobra.Command, []string) {}}
			root.AddCommand(sub)

			var buf bytes.Buffer
			sub.SetOut(&buf)
			applyColoredHelpTemplate(sub)
			sub.HelpFunc()(sub, nil)

			assert.Equal(t, tt.wantLoaded, loaded)
			out := ansi.Strip(buf.String())
			assert.Contains(t, out, "Inspect configuration.")
			if !tt.wantLoaded {
				// Without a loaded configuration, the built-in focused-help default still applies.
				assert.Contains(t, out, "--help=all", "focused help shows the help-topic hint")
			}
		})
	}
}

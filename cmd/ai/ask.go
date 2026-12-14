package ai

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/executor"
	"github.com/cloudposse/atmos/pkg/ai/interactive"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/types"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

//go:embed markdown/atmos_ai_ask.md
var askLongMarkdown string

// askParser handles flag parsing with Viper precedence for the ask command.
var askParser *flags.StandardParser

// aiAskCmd represents the ai ask command.
var askCmd = &cobra.Command{
	Use:   "ask [question]",
	Short: "Ask the AI assistant a question",
	Long:  askLongMarkdown,
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		// Bind parsed flags to Viper for precedence handling.
		v := viper.GetViper()
		if err := askParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		// Get flags from Viper (supports CLI > ENV > config > defaults).
		includePatterns := v.GetStringSlice("include")
		excludePatterns := v.GetStringSlice("exclude")
		noAutoContext := v.GetBool("no-auto-context")
		noTools := v.GetBool("no-tools")
		mcpServers := v.GetStringSlice("mcp")
		sessionID := v.GetString("session")

		// Initialize configuration. Stack graph tools load stack manifests lazily so
		// ask can start before stacks exist or while stack imports are temporarily broken.
		configAndStacksInfo := schema.ConfigAndStacksInfo{}
		atmosConfig, err := cfg.InitCliConfig(configAndStacksInfo, false)
		if err != nil {
			return err
		}

		// Check if AI is enabled.
		if !isAIEnabled(&atmosConfig) {
			return errAINotEnabled()
		}

		// Resolve provider (explicit config, auto-detected CLI tool, or anthropic) once
		// so downstream tool/MCP and logging logic see a consistent value.
		atmosConfig.AI.DefaultProvider = ai.GetProvider(&atmosConfig)

		// Apply context discovery overrides.
		if noAutoContext {
			atmosConfig.AI.Context.Enabled = false
		}
		if len(includePatterns) > 0 {
			atmosConfig.AI.Context.AutoInclude = append(atmosConfig.AI.Context.AutoInclude, includePatterns...)
		}
		if len(excludePatterns) > 0 {
			atmosConfig.AI.Context.Exclude = append(atmosConfig.AI.Context.Exclude, excludePatterns...)
		}

		// Join all arguments as the question.
		question := strings.Join(args, " ")

		log.Debug("Asking AI question", "question", question)

		// Create AI client using factory. When --mcp was given, filter MCP.Servers
		// for CLI providers, whose clients otherwise read atmosConfig.MCP.Servers
		// directly and ignore --mcp entirely (see clientConfigForMCP).
		clientConfig := clientConfigForMCP(&atmosConfig, mcpServers)
		client, err := ai.NewClient(&clientConfig)
		if err != nil {
			return fmt.Errorf("failed to create AI client: %w", err)
		}

		// Gather stack context only when send_context (or ATMOS_AI_SEND_CONTEXT) allows it,
		// and ask first when prompt_on_send is set.
		stackContext, err := resolveStackContext(&atmosConfig)
		if err != nil {
			return err
		}

		// Create tool executor (if tools are enabled).
		var toolExecutor *tools.Executor
		if !noTools && atmosConfig.AI.Tools.Enabled {
			toolsResult, toolsErr := initializeAIToolsAndExecutor(&atmosConfig, mcpServers, question)
			if isInvalidToolMode(toolsErr) {
				return toolsErr
			}
			if toolsErr != nil {
				log.Warn("Failed to initialize tools", "error", toolsErr)
				// Continue without tools rather than failing.
			}
			if toolsResult != nil {
				toolExecutor = toolsResult.Executor
				if toolsResult.MCPMgr != nil {
					defer toolsResult.MCPMgr.StopAll() //nolint:errcheck // Best-effort MCP server cleanup.
				}
			}
		}

		// Create non-interactive executor.
		exec := executor.NewExecutor(client, toolExecutor, &atmosConfig)

		// Timeout defaults to 60 seconds if not configured.
		timeoutSeconds := 60
		if atmosConfig.AI.TimeoutSeconds > 0 {
			timeoutSeconds = atmosConfig.AI.TimeoutSeconds
		}
		timeout := time.Duration(timeoutSeconds) * time.Second

		// Show a spinner that follows tool activity, and let providers that run their own
		// tools ask for approval at the terminal.
		interactiveSession, err := interactive.Attach(&atmosConfig, client, "Thinking…", timeout)
		if err != nil {
			return err
		}

		// Load or create a persisted session when --session and ai.sessions.enabled
		// are both set. Cheap no-op (no storage opened) otherwise.
		sess, err := prepareSession(context.Background(), &atmosConfig, sessionID, client.GetModel())
		if err != nil {
			return fmt.Errorf("failed to prepare session: %w", err)
		}
		defer sess.Close() // Best-effort session storage cleanup.

		turn := &askTurn{
			exec:         exec,
			interactive:  interactiveSession,
			sess:         sess,
			sessionID:    sessionID,
			timeout:      timeout,
			toolsEnabled: !noTools && toolExecutor != nil,
			stackContext: stackContext,
		}
		if atmosConfig.AI.SendContext && atmosConfig.AI.PromptOnSend {
			turn.reconsent = func() (string, error) { return resolveStackContext(&atmosConfig) }
		}

		history := append([]types.Message(nil), sess.History()...)
		answer, err := turn.run(question, question, history)
		if err != nil {
			return err
		}

		// In a terminal, keep the conversation going: the answer often ends with an offer to dig deeper.
		history = appendTurn(history, question, answer)
		return interactive.Continue(history, func(followUp string, earlier []types.Message) (string, error) {
			return turn.run(followUp, followUp, earlier)
		})
	},
}

func init() {
	// Create parser with ask-specific flags using functional options.
	askParser = flags.NewStandardParser(
		flags.WithStringSliceFlag("include", "", nil, "Add glob patterns to include in context (can be repeated)"),
		flags.WithStringSliceFlag("exclude", "", nil, "Add glob patterns to exclude from context (can be repeated)"),
		flags.WithBoolFlag("no-auto-context", "", false, "Disable automatic context discovery"),
		flags.WithBoolFlag("no-tools", "", false, "Disable tool execution"),
		flags.WithStringSliceFlag("mcp", "", nil, "MCP servers to use (comma-separated, skips auto-routing)"),
		flags.WithStringFlag("session", "s", "", "Session ID for conversation context"),
		flags.WithEnvVars("include", "ATMOS_AI_INCLUDE"),
		flags.WithEnvVars("exclude", "ATMOS_AI_EXCLUDE"),
		flags.WithEnvVars("no-auto-context", "ATMOS_AI_NO_AUTO_CONTEXT"),
		flags.WithEnvVars("no-tools", "ATMOS_AI_NO_TOOLS"),
		flags.WithEnvVars("mcp", "ATMOS_AI_MCP"),
		flags.WithEnvVars("session", "ATMOS_AI_SESSION"),
	)

	// Register flags on the command.
	askParser.RegisterFlags(askCmd)

	// Bind flags to Viper for environment variable support.
	if err := askParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	aiCmd.AddCommand(askCmd)
	internal.RegisterCommandMetadata(
		askCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/ai/ask"),
	)
}

// appendTurn returns history extended with one question and its answer. It never writes into the
// caller's slice, and prompt is what the AI actually received, so follow-ups keep any stack context.
func appendTurn(history []types.Message, prompt, answer string) []types.Message {
	out := make([]types.Message, 0, len(history)+2)
	out = append(out, history...)
	return append(
		out,
		types.Message{Role: types.RoleUser, Content: prompt},
		types.Message{Role: types.RoleAssistant, Content: answer},
	)
}

// resolveStackContext returns the redacted stack context to send with the question, or an empty
// string when the configuration does not allow sending it. With ai.prompt_on_send, the user is asked
// first. Without a terminal to ask in, nothing is sent and a warning explains why.
func resolveStackContext(atmosConfig *schema.AtmosConfiguration) (string, error) {
	send, err := ai.ShouldSendContext(atmosConfig)
	switch {
	case errors.Is(err, errUtils.ErrInteractiveNotAvailable):
		ui.Warning("Stack context was not sent: `ai.prompt_on_send` needs an interactive terminal to ask for confirmation. " +
			"Set `ai.prompt_on_send: false` to send it without asking.")
		return "", nil
	case err != nil:
		return "", err
	case !send:
		return "", nil
	}

	stackContext, err := ai.GatherStackContext(atmosConfig)
	if err != nil {
		log.Debug("Could not gather stack context", "error", err)
		return "", nil
	}
	return stackContext, nil
}

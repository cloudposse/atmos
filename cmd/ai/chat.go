package ai

import (
	"context"
	_ "embed"
	"fmt"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/pkg/ai"
	"github.com/cloudposse/atmos/pkg/ai/instructions"
	"github.com/cloudposse/atmos/pkg/ai/session"
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/tui"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

//go:embed markdown/atmos_ai_chat.md
var chatLongMarkdown string

// chatParser handles flag parsing with Viper precedence for the chat command.
var chatParser *flags.StandardParser

// getProviderFromConfig returns the current provider from configuration.
func getProviderFromConfig(atmosConfig *schema.AtmosConfiguration) string {
	return ai.GetProvider(atmosConfig)
}

// getModelFromConfig returns the model for the current provider from configuration.
// This is an independent lookup of the raw provider config and can return "" for a
// provider that has no explicit `model` set — even when the actually-constructed
// client resolves a non-empty default (e.g. claude-code CLI clients default their
// model to "claude-code"). Prefer client.GetModel() on the already-constructed
// client wherever one is available (e.g. when creating a session); this function
// remains as a fallback for call sites without a constructed client to hand.
func getModelFromConfig(atmosConfig *schema.AtmosConfiguration) string {
	provider := getProviderFromConfig(atmosConfig)
	if providerConfig, err := ai.GetProviderConfig(atmosConfig, provider); err == nil {
		return providerConfig.Model
	}
	return ""
}

// aiChatCmd represents the ai chat command.
var chatCmd = &cobra.Command{
	Use:   "chat",
	Short: "Start interactive AI chat session",
	Long:  chatLongMarkdown,
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Bind parsed flags to Viper for precedence handling.
		v := viper.GetViper()
		if err := chatParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}

		mcpServers := v.GetStringSlice("mcp")

		// Initialize configuration. Stack graph tools load stack manifests lazily so
		// chat can start before stacks exist or while stack imports are temporarily broken.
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

		log.Debug("Starting AI chat session")

		// Initialize session management if enabled.
		var manager *session.Manager
		var sess *session.Session
		var storage session.Storage

		if atmosConfig.AI.Sessions.Enabled {
			// Initialize session storage.
			storagePath := getSessionStoragePath(&atmosConfig)
			storage, err = session.NewSQLiteStorage(storagePath)
			if err != nil {
				return fmt.Errorf("failed to initialize session storage: %w", err)
			}
			defer storage.Close()

			// Create session manager.
			manager = session.NewManager(storage, atmosConfig.BasePath, atmosConfig.AI.Sessions.MaxSessions, &atmosConfig)

			// Try to resume the session from the session flag (supports CLI > ENV > config > defaults).
			sess = findChatSession(context.Background(), manager, v.GetString("session"))
		}

		// Create the AI client, for the provider of the resumed session if there is one.
		client, err := newChatClient(&atmosConfig, sess, mcpServers)
		if err != nil {
			return fmt.Errorf("failed to create AI client: %w", err)
		}

		// Create a new session when none was resumed.
		if manager != nil && sess == nil {
			sess, err = createChatSession(context.Background(), manager, v.GetString("session"), client.GetModel(), getProviderFromConfig(&atmosConfig))
			if err != nil {
				return err
			}
		}

		// Initialize tool registry and executor if tools are enabled.
		var executor *tools.Executor
		if atmosConfig.AI.Tools.Enabled {
			toolsResult, toolsErr := initializeAIToolsAndExecutor(&atmosConfig, mcpServers, "")
			if isInvalidToolMode(toolsErr) {
				return toolsErr
			}
			if toolsErr != nil {
				log.Warnf("Failed to initialize AI tools: %v", toolsErr)
			}
			if toolsResult != nil {
				executor = toolsResult.Executor
				if toolsResult.MCPMgr != nil {
					defer toolsResult.MCPMgr.StopAll() //nolint:errcheck // Best-effort MCP server cleanup.
				}
			}
		}

		// Initialize project instructions if enabled.
		ctx := context.Background()
		var memoryMgr *instructions.Manager
		if atmosConfig.AI.Instructions.Enabled {
			log.Debug("Initializing project instructions")

			// Create instructions config.
			memConfig := &instructions.Config{
				Enabled:  atmosConfig.AI.Instructions.Enabled,
				FilePath: atmosConfig.AI.Instructions.FilePath,
			}

			// Create instructions manager.
			memoryMgr = instructions.NewManager(atmosConfig.BasePath, memConfig)

			// Load instructions from ATMOS.md.
			_, err := memoryMgr.Load(ctx)
			if err != nil {
				log.Warnf("Failed to load project instructions: %v", err)
				memoryMgr = nil // Disable instructions on error
			} else {
				log.Debug("Project instructions loaded successfully")
			}
		}

		// Start chat TUI with session, tools, and instructions.
		if err := tui.RunChat(tui.ChatOptions{
			Client:        client,
			AtmosConfig:   &atmosConfig,
			Manager:       manager,
			Session:       sess,
			Executor:      executor,
			MemoryMgr:     memoryMgr,
			ClientFactory: chatClientFactory(mcpServers),
		}); err != nil {
			return fmt.Errorf("chat session failed: %w", err)
		}

		printChatExitMessage(sess)

		return nil
	},
}

// findChatSession returns the existing session with the given name, or nil when the name is empty
// or no such session exists.
func findChatSession(ctx context.Context, manager *session.Manager, name string) *session.Session {
	if name == "" {
		return nil
	}
	sess, err := manager.GetSessionByName(ctx, name)
	if err != nil {
		log.Debugf("Session '%s' not found, creating new session", name)
		return nil
	}
	log.Debugf("Resumed session: %s", sess.Name)
	return sess
}

// createChatSession creates a session for a new chat. Without a name, the session is anonymous
// and named after the current time.
func createChatSession(ctx context.Context, manager *session.Manager, name, model, provider string) (*session.Session, error) {
	if name == "" {
		name = fmt.Sprintf("session-%s", time.Now().Format("20060102-150405"))
	}
	sess, err := manager.CreateSession(ctx, session.CreateSessionParams{Name: name, Model: model, Provider: provider})
	if err != nil {
		return nil, fmt.Errorf("failed to create session: %w", err)
	}
	log.Debugf("Created new session: %s", name)
	return sess, nil
}

// newChatClient creates the AI client of a chat. A resumed session continues with the provider it
// was using, also when atmos.yaml selects another one by now: its conversation belongs to that
// provider. The provider is made the default, so tools are set up for it too. When it is no longer
// available, the chat uses the configured provider, which gets only the messages exchanged with it.
func newChatClient(atmosConfig *schema.AtmosConfiguration, sess *session.Session, mcpServers []string) (ai.Client, error) {
	configured := atmosConfig.AI.DefaultProvider
	if sess != nil && sess.Provider != "" && sess.Provider != configured {
		client, err := newProviderChatClient(atmosConfig, sess.Provider, mcpServers)
		if err == nil {
			atmosConfig.AI.DefaultProvider = sess.Provider
			return client, nil
		}
		ui.Warningf("Session %s used the AI provider %s, which is not available: %v. Using %s instead.", sess.Name, sess.Provider, err, configured)
	}

	return chatClientFactory(mcpServers)(atmosConfig)
}

// chatClientFactory returns the function that creates every client of a chat, also after a provider
// or session change. When --mcp was given, it filters MCP.Servers for CLI providers, whose clients
// otherwise read atmosConfig.MCP.Servers directly and ignore --mcp entirely (see clientConfigForMCP).
func chatClientFactory(mcpServers []string) tui.ClientFactory {
	return func(atmosConfig *schema.AtmosConfiguration) (ai.Client, error) {
		clientConfig := clientConfigForMCP(atmosConfig, mcpServers)
		return ai.NewClient(&clientConfig)
	}
}

// newProviderChatClient creates a chat client for a provider. The provider does not have to be
// listed in atmos.yaml: an auto-detected CLI provider works without settings, so the provider
// itself decides whether it is available.
func newProviderChatClient(atmosConfig *schema.AtmosConfiguration, provider string, mcpServers []string) (ai.Client, error) {
	providerConfig := *atmosConfig
	providerConfig.AI.DefaultProvider = provider
	return chatClientFactory(mcpServers)(&providerConfig)
}

func init() {
	// Create parser with chat-specific flags using functional options.
	chatParser = flags.NewStandardParser(
		flags.WithStringFlag("session", "", "", "Resume or create a named session"),
		flags.WithStringSliceFlag("mcp", "", nil, "MCP servers to use (comma-separated, skips auto-routing)"),
		flags.WithEnvVars("session", "ATMOS_AI_SESSION"),
		flags.WithEnvVars("mcp", "ATMOS_AI_MCP"),
	)

	// Register flags on the command.
	chatParser.RegisterFlags(chatCmd)

	// Bind flags to Viper for environment variable support.
	if err := chatParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}

	aiCmd.AddCommand(chatCmd)
	internal.RegisterCommandMetadata(
		chatCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/ai/chat"),
	)
}

// printChatExitMessage confirms the chat session ended and, when session persistence is
// enabled, how to resume it. Printed unconditionally so exiting the TUI (e.g. via Ctrl+C)
// never just silently drops back to the shell prompt.
func printChatExitMessage(sess *session.Session) {
	ui.Success("Chat session ended.")
	if sess != nil {
		ui.Info(fmt.Sprintf("Resume with: atmos ai chat --session %s", sess.Name))
	}
}

// getSessionStoragePath returns the path to the session storage file.
func getSessionStoragePath(atmosConfig *schema.AtmosConfiguration) string {
	sessionPath := atmosConfig.AI.Sessions.Path
	if sessionPath == "" {
		sessionPath = ".atmos/sessions"
	}

	// If path is relative, make it relative to base path.
	if !filepath.IsAbs(sessionPath) {
		sessionPath = filepath.Join(atmosConfig.BasePath, sessionPath)
	}

	return filepath.Join(sessionPath, "sessions.db")
}

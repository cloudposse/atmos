package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ai/instructions"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	// ContextKeyProjectInstructions is the context key of the stored project instructions.
	ContextKeyProjectInstructions = "ATMOS.md"
	// ContextKeyWorkingDirectory is the context key of the stored working directory.
	ContextKeyWorkingDirectory = "working_directory"
	// ContextTypeFileAccessed is the context type of a file accessed during the session.
	ContextTypeFileAccessed = "file_accessed"
)

// ExportSession exports a session to a checkpoint file.
func (m *Manager) ExportSession(ctx context.Context, sessionID string, outputPath string, opts ExportOptions) error {
	// Get session.
	session, err := m.storage.GetSession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrAISessionNotFound, err)
	}

	// Get all messages (limit 0 = no limit).
	messages, err := m.storage.GetMessages(ctx, sessionID, 0)
	if err != nil {
		return fmt.Errorf("failed to get messages: %w", err)
	}

	// Build checkpoint.
	checkpoint, err := m.buildCheckpoint(ctx, session, messages, opts)
	if err != nil {
		return err
	}

	// Determine format from file extension if not specified.
	format := opts.Format
	if format == "" {
		format = detectFormatFromPath(outputPath)
	}

	// Export based on format.
	switch format {
	case "json":
		return exportJSON(checkpoint, outputPath)
	case "yaml", "yml":
		return exportYAML(checkpoint, outputPath)
	case "markdown", "md":
		return exportMarkdown(checkpoint, outputPath)
	default:
		return fmt.Errorf("%w: %s (supported: json, yaml, markdown)", errUtils.ErrAIUnsupportedExportFormat, format)
	}
}

// ExportSessionByName exports a session by name.
func (m *Manager) ExportSessionByName(ctx context.Context, sessionName string, outputPath string, opts ExportOptions) error {
	// Get session by name.
	session, err := m.storage.GetSessionByName(ctx, m.projectPath, sessionName)
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrAISessionNotFound, err)
	}

	return m.ExportSession(ctx, session.ID, outputPath, opts)
}

// buildCheckpoint builds a checkpoint from a session and messages. It fails only when the
// project context was requested and the session's stored context cannot be read.
func (m *Manager) buildCheckpoint(ctx context.Context, session *Session, messages []*Message, opts ExportOptions) (*Checkpoint, error) {
	warnIfCheckpointMayNotReimport(session, messages)

	checkpoint := &Checkpoint{
		Version:    CheckpointVersion,
		ExportedAt: time.Now(),
		Session: CheckpointSession{
			Name:        session.Name,
			Provider:    session.Provider,
			Model:       session.Model,
			Skill:       session.Skill,
			ProjectPath: session.ProjectPath,
			CreatedAt:   session.CreatedAt,
			UpdatedAt:   session.UpdatedAt,
		},
		Messages: make([]CheckpointMessage, 0, len(messages)),
		Statistics: CheckpointStatistics{
			MessageCount: len(messages),
		},
	}

	// Add metadata if requested.
	if opts.IncludeMetadata && session.Metadata != nil {
		checkpoint.Session.Metadata = session.Metadata
	}

	// Convert messages.
	addCheckpointMessages(checkpoint, messages)

	// Add context if requested.
	if opts.IncludeContext {
		checkpointContext, err := m.extractContext(ctx, session.ID)
		if err != nil {
			return nil, err
		}
		checkpoint.Context = checkpointContext
	}

	// Get current user for exported_by field.
	if currentUser, err := user.Current(); err == nil {
		checkpoint.ExportedBy = currentUser.Username
	}

	return checkpoint, nil
}

// addCheckpointMessages converts messages into the checkpoint and counts them by role.
func addCheckpointMessages(checkpoint *Checkpoint, messages []*Message) {
	var userCount, assistantCount int
	for _, msg := range messages {
		checkpoint.Messages = append(checkpoint.Messages, CheckpointMessage{
			Role:      msg.Role,
			Content:   msg.Content,
			Provider:  msg.Provider,
			CreatedAt: msg.CreatedAt,
			Archived:  msg.Archived,
		})

		// Count message types.
		switch msg.Role {
		case "user":
			userCount++
		case "assistant":
			assistantCount++
		}
	}

	checkpoint.Statistics.UserMessages = userCount
	checkpoint.Statistics.AssistantMessages = assistantCount
}

// warnIfCheckpointMayNotReimport warns (without blocking the export) when a
// session has no recorded model or no messages. The validateCheckpointSession
// function (import.go) requires both a non-empty Model and at least one message before
// a checkpoint can be imported, so a session missing either — most commonly a
// session created against a CLI provider with no explicit `model` configured
// before this was fixed to resolve from the constructed client, or a session
// that was never actually used — would otherwise only surface as an opaque
// import failure much later. Export itself still succeeds: a user should be
// able to export for inspection even if the result won't re-import cleanly.
func warnIfCheckpointMayNotReimport(session *Session, messages []*Message) {
	switch {
	case session.Model == "" && len(messages) == 0:
		ui.Warning(fmt.Sprintf("session %q has no recorded model and no messages; the exported checkpoint will not be re-importable", session.Name))
	case session.Model == "":
		ui.Warning(fmt.Sprintf("session %q has no recorded model; the exported checkpoint will not be re-importable", session.Name))
	case len(messages) == 0:
		ui.Warning(fmt.Sprintf("session %q has no messages; the exported checkpoint will not be re-importable", session.Name))
	}
}

// exportJSON exports checkpoint as JSON.
func exportJSON(checkpoint *Checkpoint, outputPath string) error {
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create output file: %w", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(checkpoint); err != nil {
		return fmt.Errorf("failed to encode checkpoint: %w", err)
	}

	return nil
}

// exportYAML exports checkpoint as YAML.
func exportYAML(checkpoint *Checkpoint, outputPath string) error {
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create output file: %w", err)
	}
	defer file.Close()

	encoder := yaml.NewEncoder(file)
	encoder.SetIndent(2)

	if err := encoder.Encode(checkpoint); err != nil {
		return fmt.Errorf("failed to encode checkpoint: %w", err)
	}

	return nil
}

// exportMarkdown exports checkpoint as Markdown (human-readable).
func exportMarkdown(checkpoint *Checkpoint, outputPath string) error {
	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create output file: %w", err)
	}
	defer file.Close()

	writeMarkdownHeader(file, checkpoint)
	writeMarkdownStatistics(file, checkpoint.Statistics)
	writeMarkdownContext(file, checkpoint.Context)
	writeMarkdownConversation(file, checkpoint.Messages)

	return nil
}

// writeMarkdownHeader writes the session header section.
func writeMarkdownHeader(file *os.File, checkpoint *Checkpoint) {
	fmt.Fprintf(file, "# Atmos AI Session: %s\n\n", checkpoint.Session.Name)
	fmt.Fprintf(file, "**Exported:** %s\n", checkpoint.ExportedAt.Format(time.RFC3339))
	if checkpoint.ExportedBy != "" {
		fmt.Fprintf(file, "**Exported By:** %s\n", checkpoint.ExportedBy)
	}
	fmt.Fprintf(file, "**Provider:** %s\n", checkpoint.Session.Provider)
	fmt.Fprintf(file, "**Model:** %s\n", checkpoint.Session.Model)
	if checkpoint.Session.Skill != "" {
		fmt.Fprintf(file, "**Skill:** %s\n", checkpoint.Session.Skill)
	}
	fmt.Fprintf(file, "**Created:** %s\n", checkpoint.Session.CreatedAt.Format(time.RFC3339))
	fmt.Fprintf(file, "**Messages:** %d\n\n", checkpoint.Statistics.MessageCount)
}

// writeMarkdownStatistics writes the statistics section.
func writeMarkdownStatistics(file *os.File, stats CheckpointStatistics) {
	fmt.Fprintf(file, "## Statistics\n\n")
	fmt.Fprintf(file, "- Total Messages: %d\n", stats.MessageCount)
	fmt.Fprintf(file, "- User Messages: %d\n", stats.UserMessages)
	fmt.Fprintf(file, "- Assistant Messages: %d\n", stats.AssistantMessages)
	if stats.TotalTokens > 0 {
		fmt.Fprintf(file, "- Total Tokens: %d\n", stats.TotalTokens)
	}
	if stats.ToolCalls > 0 {
		fmt.Fprintf(file, "- Tool Calls: %d\n", stats.ToolCalls)
	}
	fmt.Fprintf(file, "\n")
}

// writeMarkdownContext writes the context section if present.
func writeMarkdownContext(file *os.File, ctx *CheckpointContext) {
	if ctx == nil {
		return
	}
	fmt.Fprintf(file, "## Context\n\n")
	if ctx.WorkingDirectory != "" {
		fmt.Fprintf(file, "**Working Directory:** `%s`\n\n", ctx.WorkingDirectory)
	}
	if ctx.ProjectInstructions != "" {
		fmt.Fprintf(file, "### Project Instructions\n\n```\n%s\n```\n\n", ctx.ProjectInstructions)
	}
	if len(ctx.FilesAccessed) > 0 {
		fmt.Fprintf(file, "### Files Accessed\n\n")
		for _, f := range ctx.FilesAccessed {
			fmt.Fprintf(file, "- `%s`\n", f)
		}
		fmt.Fprintf(file, "\n")
	}
}

// writeMarkdownConversation writes the conversation messages section.
func writeMarkdownConversation(file *os.File, messages []CheckpointMessage) {
	fmt.Fprintf(file, "## Conversation\n\n")
	for i, msg := range messages {
		roleLabel := strings.ToUpper(msg.Role)
		if msg.Archived {
			roleLabel += " (COMPACTED)"
		}
		fmt.Fprintf(file, "### Message %d - %s\n", i+1, roleLabel)
		fmt.Fprintf(file, "*%s*\n\n", msg.CreatedAt.Format(time.RFC3339))
		fmt.Fprintf(file, "%s\n\n", msg.Content)
		fmt.Fprintf(file, "---\n\n")
	}
}

// detectFormatFromPath detects export format from file extension.
func detectFormatFromPath(path string) string {
	if strings.HasSuffix(path, ".json") {
		return "json"
	}
	if strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml") {
		return "yaml"
	}
	if strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".markdown") {
		return "markdown"
	}

	// Default to JSON.
	return "json"
}

// extractContext extracts project context for the checkpoint: the project instructions
// (ATMOS.md), the working directory and the files recorded for the session. When the project
// has no ATMOS.md, the instructions stored with the session (for example, from an imported
// checkpoint) are used. A working directory stored with the session (from an imported
// checkpoint) is kept; otherwise the current directory is used. A failure to read the stored
// context is returned, so an export never silently drops it.
func (m *Manager) extractContext(ctx context.Context, sessionID string) (*CheckpointContext, error) {
	items, err := m.storage.GetContext(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to read session context: %w", err)
	}

	projectInstructions, found := m.loadProjectInstructions(ctx)
	checkpointContext := &CheckpointContext{ProjectInstructions: projectInstructions}
	for _, item := range items {
		switch {
		case item.ContextType == ContextTypeATMOSMD && !found:
			checkpointContext.ProjectInstructions = item.ContextValue
		case item.ContextType == ContextTypeSetting && item.ContextKey == ContextKeyWorkingDirectory:
			checkpointContext.WorkingDirectory = item.ContextValue
		case item.ContextType == ContextTypeFileAccessed:
			checkpointContext.FilesAccessed = append(checkpointContext.FilesAccessed, item.ContextValue)
		}
	}

	// Get working directory.
	if checkpointContext.WorkingDirectory == "" {
		if wd, err := os.Getwd(); err == nil {
			checkpointContext.WorkingDirectory = wd
		}
	}

	return checkpointContext, nil
}

// loadProjectInstructions returns the content of the project's ATMOS.md (the file configured
// in ai.instructions.file, ATMOS.md by default), and whether there is one that can be read. An empty
// file is found too: the project has no instructions then.
func (m *Manager) loadProjectInstructions(ctx context.Context) (string, bool) {
	filePath := instructions.DefaultConfig().FilePath
	if m.atmosConfig != nil && m.atmosConfig.AI.Instructions.FilePath != "" {
		filePath = m.atmosConfig.AI.Instructions.FilePath
	}

	manager := instructions.NewManager(m.projectPath, &instructions.Config{Enabled: true, FilePath: filePath})
	loaded, err := manager.Load(ctx)
	if err != nil {
		log.Debugf("Failed to load project instructions for export: %v", err)
		return "", false
	}
	if loaded == nil {
		return "", false
	}
	return loaded.Content, true
}

package session

import (
	"context"
	"fmt"
	"os"

	"github.com/cloudposse/atmos/pkg/ai/instructions"
	log "github.com/cloudposse/atmos/pkg/logger"
)

const (
	// ContextKeyProjectInstructions is the context key of the stored project instructions.
	ContextKeyProjectInstructions = "ATMOS.md"
	// ContextKeyWorkingDirectory is the context key of the stored working directory.
	ContextKeyWorkingDirectory = "working_directory"
	// ContextTypeFileAccessed is the context type of a file accessed during the session.
	ContextTypeFileAccessed = "file_accessed"
)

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

	checkpointContext := &CheckpointContext{
		ProjectInstructions: m.loadProjectInstructions(ctx),
	}
	for _, item := range items {
		switch {
		case item.ContextType == ContextTypeATMOSMD && checkpointContext.ProjectInstructions == "":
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
// in ai.instructions.file, ATMOS.md by default), or "" when there is none.
func (m *Manager) loadProjectInstructions(ctx context.Context) string {
	filePath := instructions.DefaultConfig().FilePath
	if m.atmosConfig != nil && m.atmosConfig.AI.Instructions.FilePath != "" {
		filePath = m.atmosConfig.AI.Instructions.FilePath
	}

	manager := instructions.NewManager(m.projectPath, &instructions.Config{Enabled: true, FilePath: filePath})
	loaded, err := manager.Load(ctx)
	if err != nil {
		log.Debugf("Failed to load project instructions for export: %v", err)
		return ""
	}
	if loaded == nil {
		return ""
	}
	return loaded.Content
}

// importContext stores the project context of a checkpoint with the imported session.
func (m *Manager) importContext(ctx context.Context, sessionID string, checkpointContext *CheckpointContext) error {
	if checkpointContext == nil {
		return nil
	}

	items := make([]*ContextItem, 0, len(checkpointContext.FilesAccessed)+2)
	if checkpointContext.ProjectInstructions != "" {
		items = append(items, &ContextItem{ContextType: ContextTypeATMOSMD, ContextKey: ContextKeyProjectInstructions, ContextValue: checkpointContext.ProjectInstructions})
	}
	if checkpointContext.WorkingDirectory != "" {
		items = append(items, &ContextItem{ContextType: ContextTypeSetting, ContextKey: ContextKeyWorkingDirectory, ContextValue: checkpointContext.WorkingDirectory})
	}
	for _, file := range checkpointContext.FilesAccessed {
		items = append(items, &ContextItem{ContextType: ContextTypeFileAccessed, ContextKey: file, ContextValue: file})
	}

	for _, item := range items {
		item.SessionID = sessionID
		if err := m.storage.AddContext(ctx, item); err != nil {
			return fmt.Errorf("failed to import session context: %w", err)
		}
	}
	return nil
}

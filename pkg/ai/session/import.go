package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
)

// ImportSession imports a session from a checkpoint file.
func (m *Manager) ImportSession(ctx context.Context, checkpointPath string, opts ImportOptions) (*Session, error) {
	// Load and validate checkpoint.
	checkpoint, err := loadAndValidateCheckpoint(checkpointPath)
	if err != nil {
		return nil, err
	}

	// Resolve import parameters.
	sessionName := resolveImportName(opts.Name, checkpoint.Session.Name)
	projectPath := resolveImportPath(opts.ProjectPath, m.projectPath)

	// Handle existing session conflicts. An existing session is replaced only after the import
	// fully succeeded, so a failed import leaves it intact.
	existing, err := m.existingSessionToReplace(ctx, projectPath, sessionName, opts.OverwriteExisting)
	if err != nil {
		return nil, err
	}

	// Create and persist session. A failed or canceled import removes it again.
	session := m.buildImportedSession(sessionName, projectPath, checkpoint)
	if err := m.storeImportedSession(ctx, session, checkpoint, existing, opts.IncludeContext); err != nil {
		return nil, errors.Join(err, m.deletePartialSession(context.WithoutCancel(ctx), session.ID))
	}

	session.MessageCount = len(checkpoint.Messages)
	return session, nil
}

// deletePartialSession deletes the session of a failed import. The error of a failed deletion names
// the session that is left. An import that failed before it created the session leaves none.
func (m *Manager) deletePartialSession(ctx context.Context, sessionID string) error {
	err := m.storage.DeleteSession(ctx, sessionID)
	if err == nil || errors.Is(err, errUtils.ErrAISessionNotFound) {
		return nil
	}
	return fmt.Errorf("failed to delete the partial session %s: %w", sessionID, err)
}

// storeImportedSession stores the session with the checkpoint's messages and, when requested, its
// context, and replaces the existing session, if any. The session gets its name only when
// it is complete: sessions are looked up by name, so a chat or an export never uses a partial one,
// also when the import is interrupted.
func (m *Manager) storeImportedSession(ctx context.Context, session *Session, checkpoint *Checkpoint, existing *Session, includeContext bool) error {
	name := session.Name
	session.Name = fmt.Sprintf("%s (importing %s)", name, session.ID)
	if err := m.storage.CreateSession(ctx, session); err != nil {
		return fmt.Errorf("failed to create session: %w", err)
	}
	if err := m.importMessages(ctx, session, checkpoint.Messages); err != nil {
		return err
	}
	if includeContext {
		if err := m.importContext(ctx, session.ID, checkpoint.Context); err != nil {
			return err
		}
	}

	session.Name = name
	session.UpdatedAt = time.Now()
	if existing != nil {
		return m.replaceSession(ctx, session, existing.ID)
	}
	if err := m.storage.UpdateSession(ctx, session); err != nil {
		return fmt.Errorf("failed to name the imported session: %w", err)
	}
	return nil
}

// sessionReplacer is implemented by storage that names a session and deletes the one it replaces in
// one transaction.
type sessionReplacer interface {
	ReplaceSession(ctx context.Context, session *Session, replacedID string) error
}

// replaceSession gives the complete session its name and deletes the session it replaces, atomically
// when the storage supports it. Otherwise a chat could start to use the new session before a failed
// deletion undoes the import.
func (m *Manager) replaceSession(ctx context.Context, session *Session, replacedID string) error {
	if replacer, ok := m.storage.(sessionReplacer); ok {
		if err := replacer.ReplaceSession(ctx, session, replacedID); err != nil {
			return fmt.Errorf("failed to replace the existing session: %w", err)
		}
		return nil
	}
	if err := m.storage.UpdateSession(ctx, session); err != nil {
		return fmt.Errorf("failed to name the imported session: %w", err)
	}
	if err := m.storage.DeleteSession(ctx, replacedID); err != nil {
		return fmt.Errorf("failed to delete existing session: %w", err)
	}
	return nil
}

// loadAndValidateCheckpoint loads and validates a checkpoint file.
func loadAndValidateCheckpoint(path string) (*Checkpoint, error) {
	checkpoint, err := loadCheckpoint(path)
	if err != nil {
		return nil, fmt.Errorf("failed to load checkpoint: %w", err)
	}
	if err := validateCheckpoint(checkpoint); err != nil {
		return nil, fmt.Errorf("invalid checkpoint: %w", err)
	}
	return checkpoint, nil
}

// resolveImportName returns the override name or falls back to the checkpoint name.
func resolveImportName(override, fallback string) string {
	if override != "" {
		return override
	}
	return fallback
}

// resolveImportPath returns the override path or falls back to the manager path.
func resolveImportPath(override, fallback string) string {
	if override != "" {
		return override
	}
	return fallback
}

// existingSessionToReplace returns the session an import replaces: the existing session with
// the same name when overwrite is allowed, or nil when there is none. It fails when the name
// is taken and overwrite is not allowed. The caller deletes the session after the import.
func (m *Manager) existingSessionToReplace(ctx context.Context, projectPath, sessionName string, overwrite bool) (*Session, error) {
	existing, err := m.storage.GetSessionByName(ctx, projectPath, sessionName)
	if err != nil || existing == nil {
		return nil, nil //nolint:nilerr,nilnil // If lookup fails, treat as no existing session.
	}
	if !overwrite {
		return nil, fmt.Errorf("%w: session '%s' already exists in project '%s'", errUtils.ErrAISessionAlreadyExists, sessionName, projectPath)
	}
	return existing, nil
}

// buildImportedSession creates a Session from checkpoint data.
func (m *Manager) buildImportedSession(name, projectPath string, checkpoint *Checkpoint) *Session {
	return &Session{
		ID:          uuid.New().String(),
		Name:        name,
		ProjectPath: projectPath,
		Model:       checkpoint.Session.Model,
		Provider:    checkpoint.Session.Provider,
		Skill:       checkpoint.Session.Skill,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
		Metadata:    checkpoint.Session.Metadata,
	}
}

// importMessages imports checkpoint messages into storage for a session. A message without a
// provider, from a checkpoint of an earlier version, gets the session's provider.
func (m *Manager) importMessages(ctx context.Context, session *Session, checkpointMsgs []CheckpointMessage) error {
	for _, checkpointMsg := range checkpointMsgs {
		msg := &Message{
			SessionID: session.ID,
			Role:      checkpointMsg.Role,
			Content:   checkpointMsg.Content,
			Provider:  messageProvider(checkpointMsg.Role, checkpointMsg.Provider, session),
			CreatedAt: checkpointMsg.CreatedAt,
			Archived:  checkpointMsg.Archived,
		}
		if err := m.storage.AddMessage(ctx, msg); err != nil {
			return fmt.Errorf("failed to import message: %w", err)
		}
	}
	return nil
}

// loadCheckpoint loads a checkpoint from a file.
// Automatically detects format based on file extension.
func loadCheckpoint(path string) (*Checkpoint, error) {
	// Read file.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read checkpoint file: %w", err)
	}

	// Detect format.
	format := detectFormatFromPath(path)

	var checkpoint Checkpoint

	// Parse based on format.
	switch format {
	case "json":
		if err := json.Unmarshal(data, &checkpoint); err != nil {
			return nil, fmt.Errorf("failed to parse JSON checkpoint: %w", err)
		}
	case "yaml", "yml":
		if err := yaml.Unmarshal(data, &checkpoint); err != nil {
			return nil, fmt.Errorf("failed to parse YAML checkpoint: %w", err)
		}
	default:
		return nil, fmt.Errorf("%w: %s (supported: json, yaml)", errUtils.ErrAIUnsupportedCheckpointFormat, format)
	}

	return &checkpoint, nil
}

// validateCheckpoint validates a checkpoint before import.
func validateCheckpoint(checkpoint *Checkpoint) error {
	if checkpoint == nil {
		return errUtils.ErrAICheckpointNil
	}

	if err := validateCheckpointVersion(checkpoint.Version); err != nil {
		return err
	}

	if err := validateCheckpointSession(&checkpoint.Session); err != nil {
		return err
	}

	if err := validateMessages(checkpoint.Messages); err != nil {
		return err
	}

	// Validate statistics match message count.
	if checkpoint.Statistics.MessageCount != len(checkpoint.Messages) {
		return fmt.Errorf("%w: count is %d but found %d", errUtils.ErrAIStatisticsMismatch, checkpoint.Statistics.MessageCount, len(checkpoint.Messages))
	}

	return nil
}

// validateCheckpointVersion checks the checkpoint version is supported.
func validateCheckpointVersion(version string) error {
	if version == "" {
		return errUtils.ErrAICheckpointVersionMissing
	}
	if version != CheckpointVersion {
		return fmt.Errorf("%w: %s (expected: %s)", errUtils.ErrAIUnsupportedCheckpointVersion, version, CheckpointVersion)
	}
	return nil
}

// validateCheckpointSession validates required session fields.
func validateCheckpointSession(session *CheckpointSession) error {
	if session.Name == "" {
		return errUtils.ErrAISessionNameRequired
	}
	if session.Provider == "" {
		return errUtils.ErrAISessionProviderRequired
	}
	if session.Model == "" {
		return errUtils.ErrAISessionModelRequired
	}
	return nil
}

// validateMessages validates the checkpoint message list.
func validateMessages(messages []CheckpointMessage) error {
	if len(messages) == 0 {
		return errUtils.ErrAICheckpointNoMessages
	}
	for i, msg := range messages {
		if msg.Role == "" {
			return fmt.Errorf("%w: message %d", errUtils.ErrAIMessageRoleRequired, i+1)
		}
		if msg.Role != "user" && msg.Role != "assistant" && msg.Role != "system" {
			return fmt.Errorf("%w: message %d has role '%s' (expected: user, assistant, system)", errUtils.ErrAIMessageInvalidRole, i+1, msg.Role)
		}
	}
	return nil
}

// ValidateCheckpointFile validates a checkpoint file without importing.
// Useful for pre-import validation or CLI dry-run.
func ValidateCheckpointFile(path string) error {
	checkpoint, err := loadCheckpoint(path)
	if err != nil {
		return err
	}

	return validateCheckpoint(checkpoint)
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

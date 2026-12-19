package session

import (
	"context"
	"encoding/json"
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

	// Handle existing session conflicts. An existing session is replaced only together with the
	// complete import, so a failed import leaves it intact.
	existing, err := m.existingSessionToReplace(ctx, projectPath, sessionName, opts.OverwriteExisting)
	if err != nil {
		return nil, err
	}
	importer, ok := m.storage.(sessionImporter)
	if !ok {
		return nil, errUtils.ErrAISessionImportUnsupported
	}
	session := m.buildImportedSession(sessionName, projectPath, checkpoint)
	var contextItems []*ContextItem
	if opts.IncludeContext {
		contextItems = importedContext(session.ID, checkpoint.Context)
	}
	if err := importer.ImportSession(ctx, session, importedMessages(session, checkpoint.Messages), contextItems, existing); err != nil {
		return nil, err
	}

	session.MessageCount = len(checkpoint.Messages)
	return session, nil
}

// sessionImporter is implemented by storage that stores a session with its messages and context, and
// deletes the session it replaces, if any, in one transaction. Other processes then never see or use
// a partial session, also when the import fails or is interrupted. It fails with ErrAISessionChanged when
// the replaced session is not in the given state anymore, so a turn that another process saved meanwhile
// is not deleted unseen.
type sessionImporter interface {
	ImportSession(ctx context.Context, session *Session, messages []*Message, contextItems []*ContextItem, replaced *Session) error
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
// is taken and overwrite is not allowed. The caller deletes the session after the import. The
// session has its message count, so the storage can detect a change until then.
func (m *Manager) existingSessionToReplace(ctx context.Context, projectPath, sessionName string, overwrite bool) (*Session, error) {
	existing, err := m.storage.GetSessionByName(ctx, projectPath, sessionName)
	if err != nil || existing == nil {
		return nil, nil //nolint:nilerr,nilnil // If lookup fails, treat as no existing session.
	}
	if !overwrite {
		return nil, fmt.Errorf("%w: session '%s' already exists in project '%s'", errUtils.ErrAISessionAlreadyExists, sessionName, projectPath)
	}
	if existing.MessageCount, err = m.storage.GetMessageCount(ctx, existing.ID); err != nil {
		return nil, err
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

// importedMessages returns the messages of a checkpoint for a session. A message without a provider,
// from a checkpoint of an earlier version, gets the session's provider.
func importedMessages(session *Session, checkpointMsgs []CheckpointMessage) []*Message {
	messages := make([]*Message, 0, len(checkpointMsgs))
	for _, checkpointMsg := range checkpointMsgs {
		messages = append(messages, &Message{
			SessionID: session.ID,
			Role:      checkpointMsg.Role,
			Content:   checkpointMsg.Content,
			Provider:  messageProvider(checkpointMsg.Role, checkpointMsg.Provider, session),
			CreatedAt: checkpointMsg.CreatedAt,
			Archived:  checkpointMsg.Archived,
		})
	}
	return messages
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

// importedContext returns the project context of a checkpoint for a session.
func importedContext(sessionID string, checkpointContext *CheckpointContext) []*ContextItem {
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
	}
	return items
}

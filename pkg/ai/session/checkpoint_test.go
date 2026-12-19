//nolint:dupl // Test files contain similar setup code by design for isolation and clarity.
package session

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	stdio "io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"modernc.org/sqlite"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ansi"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// checkpointTestStreams is a minimal iolib.Streams implementation that
// captures UI output to buffers, so tests can assert on ui.Warning content
// emitted by buildCheckpoint.
type checkpointTestStreams struct {
	stdin  stdio.Reader
	stdout stdio.Writer
	stderr stdio.Writer
}

func (s *checkpointTestStreams) Input() stdio.Reader     { return s.stdin }
func (s *checkpointTestStreams) Output() stdio.Writer    { return s.stdout }
func (s *checkpointTestStreams) Error() stdio.Writer     { return s.stderr }
func (s *checkpointTestStreams) RawOutput() stdio.Writer { return s.stdout }
func (s *checkpointTestStreams) RawError() stdio.Writer  { return s.stderr }

// captureUIOutput initializes the UI formatter against a buffer so ui.Warning
// (and other ui.* calls) can be asserted on, and returns that buffer.
func captureUIOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	stderr := &bytes.Buffer{}
	streams := &checkpointTestStreams{stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, stderr: stderr}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	return stderr
}

// plainUIOutput strips ANSI styling from captured ui.* output and collapses
// whitespace (including any word-wrap newlines/indentation the formatter
// inserts, which varies by terminal width and CI-detection) down to single
// spaces, so content assertions aren't coupled to rendering details. Without
// this, ui.Warning's markdown-aware renderer can split a styled run right in
// the middle of an asserted phrase (observed in CI: same text, same test,
// passes locally but fails under CI=true because the renderer takes a
// different styling path there) even though the visible text is identical.
func plainUIOutput(buf *bytes.Buffer) string {
	return strings.Join(strings.Fields(ansi.Strip(buf.String())), " ")
}

// TestManager_ExportSession_WarnsOnUnimportableCheckpoint verifies that
// exporting a session with no recorded model and/or no messages still
// succeeds (a user should be able to export for inspection regardless), but
// emits a ui.Warning so the eventual re-import failure isn't a surprise. See
// validateCheckpointSession, which requires both a non-empty Model and at
// least one message.
func TestManager_ExportSession_WarnsOnUnimportableCheckpoint(t *testing.T) {
	t.Run("empty model warns but still exports", func(t *testing.T) {
		manager, cleanup := setupTestManager(t)
		defer cleanup()
		ctx := context.Background()

		sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "no-model", Provider: "custom"})
		require.NoError(t, err)
		require.NoError(t, manager.storage.AddMessage(ctx, &Message{SessionID: sess.ID, Role: "user", Content: "hi", CreatedAt: time.Now()}))

		stderr := captureUIOutput(t)
		tmpFile := filepath.Join(t.TempDir(), "no-model.json")
		err = manager.ExportSession(ctx, sess.ID, tmpFile, ExportOptions{Format: "json"})
		require.NoError(t, err, "export must still succeed despite the missing model")
		plain := plainUIOutput(stderr)
		assert.Contains(t, plain, "no-model")
		assert.Contains(t, plain, "not be re-importable")
	})

	t.Run("no messages warns but still exports", func(t *testing.T) {
		manager, cleanup := setupTestManager(t)
		defer cleanup()
		ctx := context.Background()

		sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "no-messages", Model: "gpt-4", Provider: "openai"})
		require.NoError(t, err)

		stderr := captureUIOutput(t)
		tmpFile := filepath.Join(t.TempDir(), "no-messages.json")
		err = manager.ExportSession(ctx, sess.ID, tmpFile, ExportOptions{Format: "json"})
		require.NoError(t, err, "export must still succeed despite having no messages")
		plain := plainUIOutput(stderr)
		assert.Contains(t, plain, "no-messages")
		assert.Contains(t, plain, "not be re-importable")
	})

	t.Run("model and messages present: no warning", func(t *testing.T) {
		manager, cleanup := setupTestManager(t)
		defer cleanup()
		ctx := context.Background()

		sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "healthy", Model: "gpt-4", Provider: "openai"})
		require.NoError(t, err)
		require.NoError(t, manager.storage.AddMessage(ctx, &Message{SessionID: sess.ID, Role: "user", Content: "hi", CreatedAt: time.Now()}))

		stderr := captureUIOutput(t)
		tmpFile := filepath.Join(t.TempDir(), "healthy.json")
		err = manager.ExportSession(ctx, sess.ID, tmpFile, ExportOptions{Format: "json"})
		require.NoError(t, err)
		assert.NotContains(t, plainUIOutput(stderr), "not be re-importable")
	})
}

func TestManager_ExportSession(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	// Create a test session with messages.
	session, err := manager.CreateSession(ctx, CreateSessionParams{Name: "export-test", Model: "gpt-4", Provider: "openai", Metadata: map[string]interface{}{"test": "value"}})
	require.NoError(t, err)
	require.NotNil(t, session)

	// Add some messages.
	msg1 := &Message{
		SessionID: session.ID,
		Role:      "user",
		Content:   "Hello, how are you?",
		CreatedAt: time.Now(),
	}
	err = manager.storage.AddMessage(ctx, msg1)
	require.NoError(t, err)

	msg2 := &Message{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "I'm doing well, thank you!",
		CreatedAt: time.Now(),
	}
	err = manager.storage.AddMessage(ctx, msg2)
	require.NoError(t, err)

	tests := []struct {
		name    string
		format  string
		opts    ExportOptions
		wantErr bool
		check   func(t *testing.T, path string)
	}{
		{
			name:   "exports to JSON",
			format: "json",
			opts: ExportOptions{
				Format:          "json",
				IncludeMetadata: true,
				IncludeContext:  false,
			},
			wantErr: false,
			check: func(t *testing.T, path string) {
				data, err := os.ReadFile(path)
				require.NoError(t, err)

				var checkpoint Checkpoint
				err = json.Unmarshal(data, &checkpoint)
				require.NoError(t, err)

				assert.Equal(t, CheckpointVersion, checkpoint.Version)
				assert.Equal(t, "export-test", checkpoint.Session.Name)
				assert.Equal(t, "gpt-4", checkpoint.Session.Model)
				assert.Equal(t, "openai", checkpoint.Session.Provider)
				assert.Equal(t, 2, len(checkpoint.Messages))
				assert.Equal(t, 2, checkpoint.Statistics.MessageCount)
				assert.Equal(t, 1, checkpoint.Statistics.UserMessages)
				assert.Equal(t, 1, checkpoint.Statistics.AssistantMessages)
			},
		},
		{
			name:   "exports to YAML",
			format: "yaml",
			opts: ExportOptions{
				Format:          "yaml",
				IncludeMetadata: true,
				IncludeContext:  false,
			},
			wantErr: false,
			check: func(t *testing.T, path string) {
				data, err := os.ReadFile(path)
				require.NoError(t, err)

				var checkpoint Checkpoint
				err = yaml.Unmarshal(data, &checkpoint)
				require.NoError(t, err)

				assert.Equal(t, CheckpointVersion, checkpoint.Version)
				assert.Equal(t, "export-test", checkpoint.Session.Name)
				assert.Equal(t, 2, len(checkpoint.Messages))
			},
		},
		{
			name:   "exports to Markdown",
			format: "md",
			opts: ExportOptions{
				Format:          "markdown",
				IncludeMetadata: true,
				IncludeContext:  false,
			},
			wantErr: false,
			check: func(t *testing.T, path string) {
				data, err := os.ReadFile(path)
				require.NoError(t, err)

				content := string(data)
				assert.Contains(t, content, "# Atmos AI Session: export-test")
				assert.Contains(t, content, "**Provider:** openai")
				assert.Contains(t, content, "**Model:** gpt-4")
				assert.Contains(t, content, "## Statistics")
				assert.Contains(t, content, "## Conversation")
				assert.Contains(t, content, "Hello, how are you?")
				assert.Contains(t, content, "I'm doing well, thank you!")
			},
		},
		{
			name:   "auto-detects format from .json extension",
			format: "json",
			opts: ExportOptions{
				Format:          "", // Empty - should auto-detect
				IncludeMetadata: true,
			},
			wantErr: false,
			check: func(t *testing.T, path string) {
				data, err := os.ReadFile(path)
				require.NoError(t, err)

				var checkpoint Checkpoint
				err = json.Unmarshal(data, &checkpoint)
				require.NoError(t, err)
				assert.Equal(t, "export-test", checkpoint.Session.Name)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpFile := filepath.Join(t.TempDir(), "checkpoint."+tt.format)

			err := manager.ExportSession(ctx, session.ID, tmpFile, tt.opts)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.FileExists(t, tmpFile)
				if tt.check != nil {
					tt.check(t, tmpFile)
				}
			}
		})
	}
}

func TestManager_ExportSessionByName(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	// Create a test session.
	session, err := manager.CreateSession(ctx, CreateSessionParams{Name: "named-export-test", Model: "gpt-4", Provider: "openai"})
	require.NoError(t, err)

	// Add a message.
	msg := &Message{
		SessionID: session.ID,
		Role:      "user",
		Content:   "Test message",
		CreatedAt: time.Now(),
	}
	err = manager.storage.AddMessage(ctx, msg)
	require.NoError(t, err)

	tests := []struct {
		name        string
		sessionName string
		wantErr     bool
	}{
		{
			name:        "exports existing session by name",
			sessionName: "named-export-test",
			wantErr:     false,
		},
		{
			name:        "returns error for non-existent session",
			sessionName: "non-existent",
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpFile := filepath.Join(t.TempDir(), "checkpoint.json")
			opts := ExportOptions{
				Format:          "json",
				IncludeMetadata: true,
			}

			err := manager.ExportSessionByName(ctx, tt.sessionName, tmpFile, opts)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.FileExists(t, tmpFile)
			}
		})
	}
}

func TestManager_ImportSession(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	tests := []struct {
		name       string
		checkpoint *Checkpoint
		opts       ImportOptions
		setup      func(t *testing.T, manager *Manager)
		wantErr    bool
		check      func(t *testing.T, imported *Session)
	}{
		{
			name: "imports valid JSON checkpoint",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:        "imported-session",
					Provider:    "openai",
					Model:       "gpt-4",
					ProjectPath: "/test/project",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
					Metadata:    map[string]interface{}{"key": "value"},
				},
				Messages: []CheckpointMessage{
					{
						Role:      "user",
						Content:   "Hello",
						CreatedAt: time.Now(),
					},
					{
						Role:      "assistant",
						Content:   "Hi there!",
						CreatedAt: time.Now(),
					},
				},
				Statistics: CheckpointStatistics{
					MessageCount:      2,
					UserMessages:      1,
					AssistantMessages: 1,
				},
			},
			opts: ImportOptions{
				Name:              "",
				OverwriteExisting: false,
			},
			wantErr: false,
			check: func(t *testing.T, imported *Session) {
				assert.NotNil(t, imported)
				assert.Equal(t, "imported-session", imported.Name)
				assert.Equal(t, "gpt-4", imported.Model)
				assert.Equal(t, "openai", imported.Provider)
				assert.Equal(t, 2, imported.MessageCount)
			},
		},
		{
			name: "imports with custom name",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:        "original-name",
					Provider:    "openai",
					Model:       "gpt-4",
					ProjectPath: "/test/project",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
				},
				Messages: []CheckpointMessage{
					{
						Role:      "user",
						Content:   "Test",
						CreatedAt: time.Now(),
					},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1,
					UserMessages: 1,
				},
			},
			opts: ImportOptions{
				Name:              "custom-name",
				OverwriteExisting: false,
			},
			wantErr: false,
			check: func(t *testing.T, imported *Session) {
				assert.Equal(t, "custom-name", imported.Name)
			},
		},
		{
			name: "fails when session already exists without overwrite",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:        "existing-session",
					Provider:    "openai",
					Model:       "gpt-4",
					ProjectPath: "/test/project",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
				},
				Messages: []CheckpointMessage{
					{
						Role:      "user",
						Content:   "Test",
						CreatedAt: time.Now(),
					},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1,
					UserMessages: 1,
				},
			},
			opts: ImportOptions{
				Name:              "existing-session",
				OverwriteExisting: false,
			},
			setup: func(t *testing.T, manager *Manager) {
				// Create existing session.
				_, err := manager.CreateSession(ctx, CreateSessionParams{Name: "existing-session", Model: "gpt-3.5", Provider: "openai"})
				require.NoError(t, err)
			},
			wantErr: true,
		},
		{
			name: "overwrites existing session when flag is set",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:        "overwrite-session",
					Provider:    "openai",
					Model:       "gpt-4",
					ProjectPath: "/test/project",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
				},
				Messages: []CheckpointMessage{
					{
						Role:      "user",
						Content:   "New content",
						CreatedAt: time.Now(),
					},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1,
					UserMessages: 1,
				},
			},
			opts: ImportOptions{
				Name:              "overwrite-session",
				OverwriteExisting: true,
			},
			setup: func(t *testing.T, manager *Manager) {
				// Create existing session.
				_, err := manager.CreateSession(ctx, CreateSessionParams{Name: "overwrite-session", Model: "gpt-3.5", Provider: "openai"})
				require.NoError(t, err)
			},
			wantErr: false,
			check: func(t *testing.T, imported *Session) {
				assert.Equal(t, "gpt-4", imported.Model) // Should have new model.
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, manager)
			}

			// Write checkpoint to temporary file.
			tmpFile := filepath.Join(t.TempDir(), "checkpoint.json")
			data, err := json.Marshal(tt.checkpoint)
			require.NoError(t, err)
			err = os.WriteFile(tmpFile, data, 0o600)
			require.NoError(t, err)

			// Import session.
			imported, err := manager.ImportSession(ctx, tmpFile, tt.opts)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				require.NotNil(t, imported)
				if tt.check != nil {
					tt.check(t, imported)
				}
			}
		})
	}
}

func TestValidateCheckpoint(t *testing.T) {
	tests := []struct {
		name       string
		checkpoint *Checkpoint
		wantErr    bool
	}{
		{
			name: "valid checkpoint",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:        "test",
					Provider:    "openai",
					Model:       "gpt-4",
					ProjectPath: "/test",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
				},
				Messages: []CheckpointMessage{
					{
						Role:      "user",
						Content:   "Hello",
						CreatedAt: time.Now(),
					},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1,
					UserMessages: 1,
				},
			},
			wantErr: false,
		},
		{
			name:       "nil checkpoint",
			checkpoint: nil,
			wantErr:    true,
		},
		{
			name: "missing version",
			checkpoint: &Checkpoint{
				Version: "",
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			wantErr: true,
		},
		{
			name: "unsupported version",
			checkpoint: &Checkpoint{
				Version: "2.0",
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			wantErr: true,
		},
		{
			name: "missing session name",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			wantErr: true,
		},
		{
			name: "missing provider",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "test",
					Provider: "",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			wantErr: true,
		},
		{
			name: "missing model",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			wantErr: true,
		},
		{
			name: "no messages",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages:   []CheckpointMessage{},
				Statistics: CheckpointStatistics{MessageCount: 0},
			},
			wantErr: true,
		},
		{
			name: "invalid message role",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "invalid", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			wantErr: true,
		},
		{
			name: "statistics mismatch",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
					{Role: "assistant", Content: "Hi", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1, // Wrong count.
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCheckpoint(tt.checkpoint)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestDetectFormatFromPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{
			name: "detects json",
			path: "/path/to/file.json",
			want: "json",
		},
		{
			name: "detects yaml",
			path: "/path/to/file.yaml",
			want: "yaml",
		},
		{
			name: "detects yml",
			path: "/path/to/file.yml",
			want: "yaml",
		},
		{
			name: "detects markdown",
			path: "/path/to/file.md",
			want: "markdown",
		},
		{
			name: "detects markdown from .markdown",
			path: "/path/to/file.markdown",
			want: "markdown",
		},
		{
			name: "defaults to json for unknown extension",
			path: "/path/to/file.txt",
			want: "json",
		},
		{
			name: "defaults to json for no extension",
			path: "/path/to/file",
			want: "json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectFormatFromPath(tt.path)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestValidateCheckpointFile(t *testing.T) {
	tests := []struct {
		name       string
		checkpoint *Checkpoint
		wantErr    bool
	}{
		{
			name: "validates valid checkpoint file",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:        "test",
					Provider:    "openai",
					Model:       "gpt-4",
					ProjectPath: "/test",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1,
					UserMessages: 1,
				},
			},
			wantErr: false,
		},
		{
			name: "rejects invalid checkpoint file",
			checkpoint: &Checkpoint{
				Version: CheckpointVersion,
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages:   []CheckpointMessage{}, // No messages - invalid.
				Statistics: CheckpointStatistics{MessageCount: 0},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Write checkpoint to file.
			tmpFile := filepath.Join(t.TempDir(), "checkpoint.json")
			data, err := json.Marshal(tt.checkpoint)
			require.NoError(t, err)
			err = os.WriteFile(tmpFile, data, 0o600)
			require.NoError(t, err)

			// Validate file.
			err = ValidateCheckpointFile(tmpFile)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestManager_ExportImportRoundTrip(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	// Create a session with messages and metadata.
	session, err := manager.CreateSession(ctx, CreateSessionParams{Name: "roundtrip-test", Model: "gpt-4", Provider: "openai", Metadata: map[string]interface{}{
		"project": "test-project",
		"version": "1.0",
	}})
	require.NoError(t, err)

	// Add messages.
	messages := []*Message{
		{
			SessionID: session.ID,
			Role:      "user",
			Content:   "What is the capital of France?",
			CreatedAt: time.Now(),
		},
		{
			SessionID: session.ID,
			Role:      "assistant",
			Content:   "The capital of France is Paris.",
			CreatedAt: time.Now(),
		},
		{
			SessionID: session.ID,
			Role:      "user",
			Content:   "Thanks!",
			CreatedAt: time.Now(),
		},
	}

	for _, msg := range messages {
		err = manager.storage.AddMessage(ctx, msg)
		require.NoError(t, err)
	}

	// Export session.
	tmpFile := filepath.Join(t.TempDir(), "roundtrip.json")
	opts := ExportOptions{
		Format:          "json",
		IncludeMetadata: true,
		IncludeContext:  false,
	}
	err = manager.ExportSession(ctx, session.ID, tmpFile, opts)
	require.NoError(t, err)

	// Import session with different name.
	importOpts := ImportOptions{
		Name:              "roundtrip-imported",
		OverwriteExisting: false,
	}
	imported, err := manager.ImportSession(ctx, tmpFile, importOpts)
	require.NoError(t, err)
	require.NotNil(t, imported)

	// Verify imported session.
	assert.Equal(t, "roundtrip-imported", imported.Name)
	assert.Equal(t, "gpt-4", imported.Model)
	assert.Equal(t, "openai", imported.Provider)
	assert.Equal(t, 3, imported.MessageCount)

	// Verify messages were imported.
	importedMessages, err := manager.storage.GetMessages(ctx, imported.ID, 0)
	require.NoError(t, err)
	require.Equal(t, 3, len(importedMessages))

	// Check message content.
	assert.Equal(t, "user", importedMessages[0].Role)
	assert.Equal(t, "What is the capital of France?", importedMessages[0].Content)
	assert.Equal(t, "assistant", importedMessages[1].Role)
	assert.Equal(t, "The capital of France is Paris.", importedMessages[1].Content)
}

// TestManager_ExportImportRoundTrip_CLIProviderNoExplicitModel covers the
// zero-config claude-code path: a session created against a CLI provider with
// no explicit `ai.providers.claude-code.model` in atmos.yaml. Before the fix in
// cmd/ai/chat.go (session creation now resolves Model from the constructed
// client's GetModel(), which claude-code defaults to "claude-code", instead of
// the independent getModelFromConfig lookup that returns "" for an
// unconfigured provider), such a session would have Model == "" and fail
// validateCheckpointSession on import. This asserts the round trip succeeds
// once Model is populated the way cmd/ai now populates it.
func TestManager_ExportImportRoundTrip_CLIProviderNoExplicitModel(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	// Model here mirrors claude-code's resolved default model (see
	// pkg/ai/agent/claudecode.NewClient / base.ExtractConfig), simulating what
	// cmd/ai/chat.go now records via client.GetModel() for a zero-config
	// CLI-provider session, rather than the blank string the old
	// getModelFromConfig-only lookup would have produced.
	sess, err := manager.CreateSession(ctx, CreateSessionParams{
		Name:     "cli-provider-no-model",
		Model:    "claude-code",
		Provider: "claude-code",
	})
	require.NoError(t, err)

	require.NoError(t, manager.storage.AddMessage(ctx, &Message{
		SessionID: sess.ID,
		Role:      "user",
		Content:   "What stacks do I have?",
		CreatedAt: time.Now(),
	}))

	tmpFile := filepath.Join(t.TempDir(), "cli-provider.json")
	err = manager.ExportSession(ctx, sess.ID, tmpFile, ExportOptions{Format: "json"})
	require.NoError(t, err)

	imported, err := manager.ImportSession(ctx, tmpFile, ImportOptions{Name: "cli-provider-no-model-imported"})
	require.NoError(t, err)
	require.NotNil(t, imported)
	assert.Equal(t, "claude-code", imported.Model)
	assert.Equal(t, "claude-code", imported.Provider)
	assert.Equal(t, 1, imported.MessageCount)
}

func TestManager_ExportSession_ErrorHandling(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	tests := []struct {
		name       string
		sessionID  string
		outputPath string
		opts       ExportOptions
		setup      func() string
		wantErr    bool
		errMsg     string
	}{
		{
			name:       "returns error for non-existent session",
			sessionID:  "non-existent-id",
			outputPath: filepath.Join(t.TempDir(), "test.json"),
			opts:       ExportOptions{Format: "json"},
			wantErr:    true,
		},
		{
			name:       "returns error for unsupported format",
			sessionID:  "test-id",
			outputPath: filepath.Join(t.TempDir(), "test.txt"),
			opts:       ExportOptions{Format: "unsupported"},
			setup: func() string {
				session, err := manager.CreateSession(ctx, CreateSessionParams{Name: "test", Model: "gpt-4", Provider: "openai"})
				require.NoError(t, err)
				err = manager.AddMessage(ctx, session.ID, "user", "test")
				require.NoError(t, err)
				return session.ID
			},
			wantErr: true,
			errMsg:  "unsupported export format",
		},
		{
			name:       "returns error for invalid output path",
			sessionID:  "test-id",
			outputPath: filepath.Join(t.TempDir(), "nonexistent", "subdir", "test.json"),
			opts:       ExportOptions{Format: "json"},
			setup: func() string {
				session, err := manager.CreateSession(ctx, CreateSessionParams{Name: "test", Model: "gpt-4", Provider: "openai"})
				require.NoError(t, err)
				err = manager.AddMessage(ctx, session.ID, "user", "test")
				require.NoError(t, err)
				return session.ID
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sessionID := tt.sessionID
			if tt.setup != nil {
				sessionID = tt.setup()
			}

			err := manager.ExportSession(ctx, sessionID, tt.outputPath, tt.opts)

			if tt.wantErr {
				assert.Error(t, err)
				if tt.errMsg != "" {
					assert.Contains(t, err.Error(), tt.errMsg)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestManager_BuildCheckpoint(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	ctx := context.Background()

	// Create a session with metadata.
	session, err := manager.CreateSession(ctx, CreateSessionParams{Name: "test-checkpoint", Model: "gpt-4", Provider: "openai", Skill: "test-skill", Metadata: map[string]interface{}{
		"key1": "value1",
		"key2": 42,
	}})
	require.NoError(t, err)

	// Create messages with different roles.
	messages := []*Message{
		{SessionID: session.ID, Role: "user", Content: "Question 1", CreatedAt: time.Now()},
		{SessionID: session.ID, Role: "assistant", Content: "Answer 1", CreatedAt: time.Now()},
		{SessionID: session.ID, Role: "user", Content: "Question 2", CreatedAt: time.Now()},
		{SessionID: session.ID, Role: "assistant", Content: "Answer 2", CreatedAt: time.Now()},
		{SessionID: session.ID, Role: "system", Content: "System message", CreatedAt: time.Now()},
	}

	tests := []struct {
		name     string
		opts     ExportOptions
		messages []*Message
		check    func(t *testing.T, checkpoint *Checkpoint)
	}{
		{
			name: "builds checkpoint with metadata",
			opts: ExportOptions{
				IncludeMetadata: true,
				IncludeContext:  false,
			},
			messages: messages,
			check: func(t *testing.T, checkpoint *Checkpoint) {
				assert.NotNil(t, checkpoint)
				assert.Equal(t, CheckpointVersion, checkpoint.Version)
				assert.Equal(t, "test-checkpoint", checkpoint.Session.Name)
				assert.Equal(t, "gpt-4", checkpoint.Session.Model)
				assert.Equal(t, "openai", checkpoint.Session.Provider)
				assert.Equal(t, "test-skill", checkpoint.Session.Skill)
				assert.Equal(t, 5, checkpoint.Statistics.MessageCount)
				assert.Equal(t, 2, checkpoint.Statistics.UserMessages)
				assert.Equal(t, 2, checkpoint.Statistics.AssistantMessages)
				assert.NotNil(t, checkpoint.Session.Metadata)
				assert.Nil(t, checkpoint.Context)
			},
		},
		{
			name: "builds checkpoint without metadata",
			opts: ExportOptions{
				IncludeMetadata: false,
				IncludeContext:  false,
			},
			messages: messages,
			check: func(t *testing.T, checkpoint *Checkpoint) {
				assert.NotNil(t, checkpoint)
				assert.Nil(t, checkpoint.Session.Metadata)
				assert.Nil(t, checkpoint.Context)
			},
		},
		{
			name: "builds checkpoint with context",
			opts: ExportOptions{
				IncludeMetadata: true,
				IncludeContext:  true,
			},
			messages: messages,
			check: func(t *testing.T, checkpoint *Checkpoint) {
				assert.NotNil(t, checkpoint)
				assert.NotNil(t, checkpoint.Context)
				// Working directory should be set by extractContext.
				assert.NotEmpty(t, checkpoint.Context.WorkingDirectory)
			},
		},
		{
			name: "builds checkpoint with no messages",
			opts: ExportOptions{
				IncludeMetadata: false,
				IncludeContext:  false,
			},
			messages: []*Message{},
			check: func(t *testing.T, checkpoint *Checkpoint) {
				assert.NotNil(t, checkpoint)
				assert.Equal(t, 0, len(checkpoint.Messages))
				assert.Equal(t, 0, checkpoint.Statistics.MessageCount)
				assert.Equal(t, 0, checkpoint.Statistics.UserMessages)
				assert.Equal(t, 0, checkpoint.Statistics.AssistantMessages)
			},
		},
		{
			name: "counts message types correctly",
			opts: ExportOptions{
				IncludeMetadata: false,
				IncludeContext:  false,
			},
			messages: []*Message{
				{SessionID: session.ID, Role: "user", Content: "Q1", CreatedAt: time.Now()},
				{SessionID: session.ID, Role: "user", Content: "Q2", CreatedAt: time.Now()},
				{SessionID: session.ID, Role: "user", Content: "Q3", CreatedAt: time.Now()},
				{SessionID: session.ID, Role: "assistant", Content: "A1", CreatedAt: time.Now()},
			},
			check: func(t *testing.T, checkpoint *Checkpoint) {
				assert.Equal(t, 4, checkpoint.Statistics.MessageCount)
				assert.Equal(t, 3, checkpoint.Statistics.UserMessages)
				assert.Equal(t, 1, checkpoint.Statistics.AssistantMessages)
			},
		},
		{
			name: "includes archived messages",
			opts: ExportOptions{
				IncludeMetadata: false,
				IncludeContext:  false,
			},
			messages: []*Message{
				{SessionID: session.ID, Role: "user", Content: "Q1", CreatedAt: time.Now(), Archived: true},
				{SessionID: session.ID, Role: "assistant", Content: "A1", CreatedAt: time.Now(), Archived: false},
			},
			check: func(t *testing.T, checkpoint *Checkpoint) {
				assert.Equal(t, 2, len(checkpoint.Messages))
				assert.True(t, checkpoint.Messages[0].Archived)
				assert.False(t, checkpoint.Messages[1].Archived)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkpoint, err := manager.buildCheckpoint(context.Background(), session, tt.messages, tt.opts)
			require.NoError(t, err)
			require.NotNil(t, checkpoint)
			tt.check(t, checkpoint)
		})
	}
}

func TestExtractContext(t *testing.T) {
	manager, cleanup := setupTestManager(t)
	defer cleanup()

	checkpointContext, err := manager.extractContext(context.Background(), "no-such-session")
	require.NoError(t, err)

	assert.NotNil(t, checkpointContext)
	// Working directory should be set.
	assert.NotEmpty(t, checkpointContext.WorkingDirectory)
	// The test project has no ATMOS.md and the session has no stored context.
	assert.Empty(t, checkpointContext.ProjectInstructions)
	assert.Empty(t, checkpointContext.FilesAccessed)
}

func TestExportJSON_ErrorHandling(t *testing.T) {
	checkpoint := &Checkpoint{
		Version:    CheckpointVersion,
		ExportedAt: time.Now(),
		Session: CheckpointSession{
			Name:     "test",
			Provider: "openai",
			Model:    "gpt-4",
		},
		Messages:   []CheckpointMessage{{Role: "user", Content: "test", CreatedAt: time.Now()}},
		Statistics: CheckpointStatistics{MessageCount: 1},
	}

	tests := []struct {
		name       string
		outputPath string
		wantErr    bool
	}{
		{
			name:       "fails with invalid directory",
			outputPath: filepath.Join(t.TempDir(), "nonexistent", "subdir", "test.json"),
			wantErr:    true,
		},
		{
			name:       "succeeds with valid path",
			outputPath: filepath.Join(t.TempDir(), "valid.json"),
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := exportJSON(checkpoint, tt.outputPath)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.FileExists(t, tt.outputPath)
			}
		})
	}
}

func TestExportYAML_ErrorHandling(t *testing.T) {
	checkpoint := &Checkpoint{
		Version:    CheckpointVersion,
		ExportedAt: time.Now(),
		Session: CheckpointSession{
			Name:     "test",
			Provider: "openai",
			Model:    "gpt-4",
		},
		Messages:   []CheckpointMessage{{Role: "user", Content: "test", CreatedAt: time.Now()}},
		Statistics: CheckpointStatistics{MessageCount: 1},
	}

	tests := []struct {
		name       string
		outputPath string
		wantErr    bool
	}{
		{
			name:       "fails with invalid directory",
			outputPath: filepath.Join(t.TempDir(), "nonexistent", "subdir", "test.yaml"),
			wantErr:    true,
		},
		{
			name:       "succeeds with valid path",
			outputPath: filepath.Join(t.TempDir(), "valid.yaml"),
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := exportYAML(checkpoint, tt.outputPath)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.FileExists(t, tt.outputPath)
			}
		})
	}
}

func TestExportMarkdown_ErrorHandling(t *testing.T) {
	checkpoint := &Checkpoint{
		Version:    CheckpointVersion,
		ExportedAt: time.Now(),
		Session: CheckpointSession{
			Name:     "test",
			Provider: "openai",
			Model:    "gpt-4",
		},
		Messages:   []CheckpointMessage{{Role: "user", Content: "test", CreatedAt: time.Now()}},
		Statistics: CheckpointStatistics{MessageCount: 1},
	}

	tests := []struct {
		name       string
		outputPath string
		wantErr    bool
	}{
		{
			name:       "fails with invalid directory",
			outputPath: filepath.Join(t.TempDir(), "nonexistent", "subdir", "test.md"),
			wantErr:    true,
		},
		{
			name:       "succeeds with valid path",
			outputPath: filepath.Join(t.TempDir(), "valid.md"),
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := exportMarkdown(checkpoint, tt.outputPath)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.FileExists(t, tt.outputPath)
			}
		})
	}
}

func TestExportMarkdown_Content(t *testing.T) {
	tests := []struct {
		name       string
		checkpoint *Checkpoint
		check      func(t *testing.T, content string)
	}{
		{
			name: "includes all session info",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				ExportedBy: "test-user",
				Session: CheckpointSession{
					Name:        "test-session",
					Provider:    "openai",
					Model:       "gpt-4",
					Skill:       "general",
					ProjectPath: "/test/project",
					CreatedAt:   time.Now(),
					UpdatedAt:   time.Now(),
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Hello", CreatedAt: time.Now()},
					{Role: "assistant", Content: "Hi", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{
					MessageCount:      2,
					UserMessages:      1,
					AssistantMessages: 1,
				},
			},
			check: func(t *testing.T, content string) {
				assert.Contains(t, content, "# Atmos AI Session: test-session")
				assert.Contains(t, content, "**Provider:** openai")
				assert.Contains(t, content, "**Model:** gpt-4")
				assert.Contains(t, content, "**Skill:** general")
				assert.Contains(t, content, "**Exported By:** test-user")
				assert.Contains(t, content, "## Statistics")
				assert.Contains(t, content, "- Total Messages: 2")
				assert.Contains(t, content, "- User Messages: 1")
				assert.Contains(t, content, "- Assistant Messages: 1")
			},
		},
		{
			name: "includes optional statistics",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Test", CreatedAt: time.Now()},
				},
				Statistics: CheckpointStatistics{
					MessageCount: 1,
					TotalTokens:  5000,
					ToolCalls:    10,
				},
			},
			check: func(t *testing.T, content string) {
				assert.Contains(t, content, "- Total Tokens: 5000")
				assert.Contains(t, content, "- Tool Calls: 10")
			},
		},
		{
			name: "includes context when present",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Test", CreatedAt: time.Now()},
				},
				Context: &CheckpointContext{
					WorkingDirectory:    "/test/dir",
					ProjectInstructions: "This is project instructions",
					FilesAccessed:       []string{"file1.go", "file2.go", "file3.go"},
				},
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			check: func(t *testing.T, content string) {
				assert.Contains(t, content, "## Context")
				assert.Contains(t, content, "**Working Directory:** `/test/dir`")
				assert.Contains(t, content, "### Project Instructions")
				assert.Contains(t, content, "This is project instructions")
				assert.Contains(t, content, "### Files Accessed")
				assert.Contains(t, content, "- `file1.go`")
				assert.Contains(t, content, "- `file2.go`")
				assert.Contains(t, content, "- `file3.go`")
			},
		},
		{
			name: "marks archived messages",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Old message", CreatedAt: time.Now(), Archived: true},
					{Role: "assistant", Content: "New message", CreatedAt: time.Now(), Archived: false},
				},
				Statistics: CheckpointStatistics{MessageCount: 2},
			},
			check: func(t *testing.T, content string) {
				assert.Contains(t, content, "USER (COMPACTED)")
				assert.Contains(t, content, "Old message")
				assert.Contains(t, content, "ASSISTANT")
				assert.Contains(t, content, "New message")
			},
		},
		{
			name: "handles empty optional fields gracefully",
			checkpoint: &Checkpoint{
				Version:    CheckpointVersion,
				ExportedAt: time.Now(),
				ExportedBy: "",
				Session: CheckpointSession{
					Name:     "test",
					Provider: "openai",
					Model:    "gpt-4",
					Skill:    "",
				},
				Messages: []CheckpointMessage{
					{Role: "user", Content: "Test", CreatedAt: time.Now()},
				},
				Context:    nil,
				Statistics: CheckpointStatistics{MessageCount: 1},
			},
			check: func(t *testing.T, content string) {
				// Should not contain empty optional fields.
				assert.NotContains(t, content, "**Exported By:**")
				assert.NotContains(t, content, "**Skill:**")
				assert.NotContains(t, content, "## Context")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpFile := filepath.Join(t.TempDir(), "test.md")
			err := exportMarkdown(tt.checkpoint, tmpFile)
			require.NoError(t, err)

			data, err := os.ReadFile(tmpFile)
			require.NoError(t, err)

			content := string(data)
			tt.check(t, content)
		})
	}
}

// newContextTestManager returns a manager for a project directory that may hold an ATMOS.md.
func newContextTestManager(t *testing.T, projectDir string, atmosConfig *schema.AtmosConfiguration) *Manager {
	t.Helper()
	storage, err := NewSQLiteStorage(filepath.Join(t.TempDir(), "sessions.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	return NewManager(storage, projectDir, DefaultMaxSessions, atmosConfig)
}

// contextValues maps the context keys of items to their values.
func contextValues(items []*ContextItem) map[string]string {
	values := make(map[string]string, len(items))
	for _, item := range items {
		values[item.ContextType+"/"+item.ContextKey] = item.ContextValue
	}
	return values
}

// createSessionWithMessages creates a session with one exchange.
func createSessionWithMessages(t *testing.T, manager *Manager, name string) *Session {
	t.Helper()
	ctx := context.Background()
	sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: name, Model: "test-model", Provider: "anthropic"})
	require.NoError(t, err)
	require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleUser, "question"))
	require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleAssistant, "answer"))
	return sess
}

func TestExportSession_ContextIncludesProjectInstructions(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("# Rules\n\nUse dev first."), 0o600))
	manager := newContextTestManager(t, projectDir, nil)
	createSessionWithMessages(t, manager, "with-context")
	ctx := context.Background()

	withContext := filepath.Join(t.TempDir(), "with.json")
	require.NoError(t, manager.ExportSessionByName(ctx, "with-context", withContext, ExportOptions{IncludeContext: true}))
	checkpoint, err := loadCheckpoint(withContext)
	require.NoError(t, err)
	require.NotNil(t, checkpoint.Context)
	assert.Equal(t, "# Rules\n\nUse dev first.", checkpoint.Context.ProjectInstructions)

	// Negative path: without --context no project context is exported.
	withoutContext := filepath.Join(t.TempDir(), "without.json")
	require.NoError(t, manager.ExportSessionByName(ctx, "with-context", withoutContext, ExportOptions{IncludeContext: false}))
	checkpoint, err = loadCheckpoint(withoutContext)
	require.NoError(t, err)
	assert.Nil(t, checkpoint.Context)
}

func TestExportSession_ContextUsesConfiguredInstructionsFile(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "docs", "AI.md"), []byte("custom file"), 0o600))
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.AI.Instructions.FilePath = filepath.Join("docs", "AI.md")
	manager := newContextTestManager(t, projectDir, atmosConfig)

	content, found := manager.loadProjectInstructions(context.Background())
	assert.True(t, found)
	assert.Equal(t, "custom file", content)
}

func TestImportSession_HonorsContextOption(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("source instructions"), 0o600))
	source := newContextTestManager(t, projectDir, nil)
	createSessionWithMessages(t, source, "shared")
	ctx := context.Background()
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, source.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))

	// The target project has no ATMOS.md of its own.
	target := newContextTestManager(t, t.TempDir(), nil)

	imported, err := target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "with-context", IncludeContext: true})
	require.NoError(t, err)
	items, err := target.GetContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "source instructions", contextValues(items)[ContextTypeATMOSMD+"/"+ContextKeyProjectInstructions])
	reExported, err := target.extractContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "source instructions", reExported.ProjectInstructions,
		"re-exporting keeps the imported instructions when the project has none")

	// Negative path: --context=false imports the conversation only.
	imported, err = target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "without-context", IncludeContext: false})
	require.NoError(t, err)
	items, err = target.GetContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Empty(t, items)
	assert.Equal(t, 2, imported.MessageCount)
}

// storeImportedContext stores the context of a checkpoint with a session, as an import does.
func storeImportedContext(t *testing.T, manager *Manager, sessionID string, checkpointContext *CheckpointContext) {
	t.Helper()
	for _, item := range importedContext(sessionID, checkpointContext) {
		require.NoError(t, manager.storage.AddContext(context.Background(), item))
	}
}

func TestImportContext_AllFields(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	sess := createSessionWithMessages(t, manager, "fields")
	ctx := context.Background()

	assert.Empty(t, importedContext(sess.ID, nil))
	storeImportedContext(t, manager, sess.ID, &CheckpointContext{
		ProjectInstructions: "rules",
		WorkingDirectory:    "work",
		FilesAccessed:       []string{"a.yaml", "b.yaml"},
	})

	items, err := manager.GetContext(ctx, sess.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		ContextTypeATMOSMD + "/" + ContextKeyProjectInstructions: "rules",
		ContextTypeSetting + "/" + ContextKeyWorkingDirectory:    "work",
		ContextTypeFileAccessed + "/a.yaml":                      "a.yaml",
		ContextTypeFileAccessed + "/b.yaml":                      "b.yaml",
	}, contextValues(items))

	exported, err := manager.extractContext(ctx, sess.ID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a.yaml", "b.yaml"}, exported.FilesAccessed)
	assert.Equal(t, "rules", exported.ProjectInstructions)
	assert.Equal(t, "work", exported.WorkingDirectory, "the imported working directory is kept")
}

// sqliteDB returns the database of the manager's SQLite storage, so a test can make one table
// fail without mocking the storage.
func sqliteDB(t *testing.T, manager *Manager) *sql.DB {
	t.Helper()
	storage, ok := manager.storage.(*SQLiteStorage)
	require.True(t, ok, "the test manager uses SQLite storage")
	return storage.db
}

// TestImportSession_ContextWriteFailureRollsBack verifies a failed context write fails the
// import and removes the half-imported session instead of leaving it without its context.
func TestImportSession_ContextWriteFailureRollsBack(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("source instructions"), 0o600))
	source := newContextTestManager(t, projectDir, nil)
	createSessionWithMessages(t, source, "shared")
	ctx := context.Background()
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, source.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))

	target := newContextTestManager(t, t.TempDir(), nil)
	_, err := sqliteDB(t, target).ExecContext(ctx,
		`CREATE TRIGGER fail_context BEFORE INSERT ON session_context BEGIN SELECT RAISE(FAIL, 'context write failed'); END`)
	require.NoError(t, err)

	_, err = target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "with-context", IncludeContext: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to import session context")
	sessions, err := target.ListSessions(ctx)
	require.NoError(t, err)
	assert.Empty(t, sessions, "the failed import is rolled back")

	// Negative path: without --context the context table is not written, so the import succeeds.
	imported, err := target.ImportSession(ctx, checkpointPath, ImportOptions{Name: "without-context", IncludeContext: false})
	require.NoError(t, err)
	assert.Equal(t, 2, imported.MessageCount)
}

// TestExportSession_ContextReadFailureFails verifies a failure to read the stored session
// context fails an export with --context instead of silently writing a checkpoint without it.
// An export without --context does not read it and still succeeds.
func TestExportSession_ContextReadFailureFails(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	createSessionWithMessages(t, manager, "broken-context")
	ctx := context.Background()
	_, err := sqliteDB(t, manager).ExecContext(ctx, `DROP TABLE session_context`)
	require.NoError(t, err)

	err = manager.ExportSessionByName(ctx, "broken-context", filepath.Join(t.TempDir(), "with.json"), ExportOptions{IncludeContext: true})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read session context")

	require.NoError(t, manager.ExportSessionByName(ctx, "broken-context", filepath.Join(t.TempDir(), "without.json"),
		ExportOptions{IncludeContext: false}))
}

// TestExtractContext_KeepsImportedWorkingDirectory verifies re-exporting an imported session
// keeps the working directory from its checkpoint, while a session without one uses the
// current directory.
func TestExtractContext_KeepsImportedWorkingDirectory(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	ctx := context.Background()
	imported := createSessionWithMessages(t, manager, "imported")
	storeImportedContext(t, manager, imported.ID, &CheckpointContext{WorkingDirectory: "/source/project"})

	extracted, err := manager.extractContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "/source/project", extracted.WorkingDirectory)

	fresh := createSessionWithMessages(t, manager, "fresh")
	extracted, err = manager.extractContext(ctx, fresh.ID)
	require.NoError(t, err)
	wd, err := os.Getwd()
	require.NoError(t, err)
	assert.Equal(t, wd, extracted.WorkingDirectory)
}

// TestLoadProjectInstructions_UnreadableFileIsSkipped verifies an ATMOS.md that exists but
// cannot be read is skipped (exported as no instructions) instead of failing the export.
func TestLoadProjectInstructions_UnreadableFileIsSkipped(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	// A directory named ATMOS.md passes the existence check but cannot be read as a file.
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "ATMOS.md"), 0o755))
	manager := newContextTestManager(t, projectDir, nil)

	content, found := manager.loadProjectInstructions(context.Background())
	assert.Empty(t, content)
	assert.False(t, found)
}

// TestImportSession_FailedOverwriteKeepsOriginal verifies an import that replaces an existing
// session deletes it only after the import succeeded: a failed context write leaves the
// original session and its messages in place.
func TestImportSession_FailedOverwriteKeepsOriginal(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), []byte("instructions"), 0o600))
	manager := newContextTestManager(t, projectDir, nil)
	ctx := context.Background()
	original := createSessionWithMessages(t, manager, "shared")
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, manager.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))

	_, err := sqliteDB(t, manager).ExecContext(ctx,
		`CREATE TRIGGER fail_context BEFORE INSERT ON session_context BEGIN SELECT RAISE(FAIL, 'context write failed'); END`)
	require.NoError(t, err)

	_, err = manager.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", IncludeContext: true, OverwriteExisting: true})
	require.Error(t, err)

	sessions, err := manager.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1, "only the original session remains")
	assert.Equal(t, original.ID, sessions[0].ID)
	messages, err := manager.GetMessages(ctx, original.ID, 0)
	require.NoError(t, err)
	require.Len(t, messages, 2)
	assert.Equal(t, "question", messages[0].Content)
	assert.Equal(t, "answer", messages[1].Content)

	// Negative path: a successful overwrite replaces the original.
	replaced, err := manager.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", IncludeContext: false, OverwriteExisting: true})
	require.NoError(t, err)
	sessions, err = manager.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, replaced.ID, sessions[0].ID)
	assert.NotEqual(t, original.ID, replaced.ID)
}

// importObserver holds the function the SQL function observe_import() calls. A database trigger can so
// run Go code while an import is in progress.
var importObserver = func() *atomic.Pointer[func()] {
	observer := &atomic.Pointer[func()]{}
	sqlite.MustRegisterScalarFunction("observe_import", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		if observe := observer.Load(); observe != nil {
			(*observe)()
		}
		return nil, nil
	})
	return observer
}()

// TestImportSession_PartialImportIsNeverVisible verifies another process sees only the original
// session while an import over it writes the session, its messages and its context, and that a
// canceled import changes nothing. Not parallel: it sets importObserver.
func TestImportSession_PartialImportIsNeverVisible(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	projectDir := t.TempDir()
	open := func() *Manager {
		storage, err := NewSQLiteStorage(path)
		require.NoError(t, err)
		t.Cleanup(func() { _ = storage.Close() })
		return NewManager(storage, projectDir, DefaultMaxSessions, nil)
	}
	manager, other := open(), open()
	ctx := context.Background()
	original := createSessionWithMessages(t, manager, "shared")
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, manager.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{IncludeContext: true}))
	for _, event := range []string{"INSERT ON sessions", "INSERT ON messages", "INSERT ON session_context", "DELETE ON sessions"} {
		_, err := sqliteDB(t, manager).ExecContext(ctx, "CREATE TRIGGER \"observe "+event+"\" AFTER "+event+" BEGIN SELECT observe_import(); END")
		require.NoError(t, err)
	}
	options := ImportOptions{Name: "shared", IncludeContext: true, OverwriteExisting: true}

	importCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var seen [][]string
	cancelAt := 3
	observe := func() {
		ids := []string{}
		sessions, err := other.ListSessions(ctx)
		assert.NoError(t, err)
		for _, sess := range sessions {
			ids = append(ids, sess.ID)
		}
		seen = append(seen, ids)
		if len(seen) == cancelAt {
			cancel()
		}
	}
	importObserver.Store(&observe)
	t.Cleanup(func() { importObserver.Store(nil) })

	_, err := manager.ImportSession(importCtx, checkpointPath, options)
	require.Error(t, err)
	require.Len(t, seen, cancelAt, "the import stops when it is canceled")
	sessions, err := manager.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, original.ID, sessions[0].ID)

	seen, cancelAt = nil, 0
	imported, err := manager.ImportSession(ctx, checkpointPath, options)
	require.NoError(t, err)
	require.Len(t, seen, 5, "the session, two messages, the working directory and the deletion")
	for _, ids := range seen {
		assert.Equal(t, []string{original.ID}, ids)
	}
	sessions, err = other.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, imported.ID, sessions[0].ID)
	assert.Equal(t, "shared", sessions[0].Name)
}

// TestImportSession_FailedReplacementKeepsOriginal verifies an import that cannot delete the session
// it replaces leaves only the original session.
func TestImportSession_FailedReplacementKeepsOriginal(t *testing.T) {
	t.Parallel()

	manager := newContextTestManager(t, t.TempDir(), nil)
	ctx := context.Background()
	original := createSessionWithMessages(t, manager, "shared")
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, manager.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{}))
	db := sqliteDB(t, manager)
	_, err := db.ExecContext(ctx, "CREATE TRIGGER fail_replace BEFORE DELETE ON sessions BEGIN SELECT RAISE(FAIL, 'replace failed'); END")
	require.NoError(t, err)

	_, err = manager.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", OverwriteExisting: true})
	require.ErrorContains(t, err, "replace failed")

	sessions, err := manager.ListSessions(ctx)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, original.ID, sessions[0].ID)
	var messages int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM messages").Scan(&messages))
	assert.Equal(t, 2, messages, "no message of the import is left")
}

// afterSnapshotStorage calls afterSnapshot once an import selected the session it replaces, to act as
// another process at that moment.
type afterSnapshotStorage struct {
	*SQLiteStorage
	afterSnapshot func(sessionID string)
}

func (s *afterSnapshotStorage) SnapshotSession(ctx context.Context, projectPath, name string) (*sessionSnapshot, error) {
	snapshot, err := s.SQLiteStorage.SnapshotSession(ctx, projectPath, name)
	if snapshot != nil {
		s.afterSnapshot(snapshot.id)
	}
	return snapshot, err
}

// TestImportSession_ReplacedSessionChanged verifies an import that replaces a session fails, and changes
// nothing, when the session was changed after the import selected it: the change would be lost.
func TestImportSession_ReplacedSessionChanged(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	for name, tt := range map[string]struct {
		change       func(t *testing.T, manager *Manager, sessionID string)
		wantMessages int
		wantReplaced bool
	}{
		"unchanged": {change: func(*testing.T, *Manager, string) {}, wantMessages: 2, wantReplaced: true},
		"message saved": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				// The message is stored before the session's update time is.
				require.NoError(t, manager.storage.AddMessage(ctx, &Message{SessionID: sessionID, Role: RoleUser, Content: "late", CreatedAt: time.Now()}))
			},
			wantMessages: 3,
		},
		"session updated": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				sess, err := manager.GetSession(ctx, sessionID)
				require.NoError(t, err)
				sess.UpdatedAt = sess.UpdatedAt.Add(time.Second)
				require.NoError(t, manager.UpdateSession(ctx, sess))
			},
			wantMessages: 2,
		},
		"session renamed": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				// The chat stores a new name without a new update time.
				_, err := sqliteDB(t, manager).Exec(`UPDATE sessions SET name = 'renamed' WHERE id = ?`, sessionID)
				require.NoError(t, err)
			},
			wantMessages: 2,
		},
		"session compacted": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				messages, err := manager.GetMessages(ctx, sessionID, 0)
				require.NoError(t, err)
				require.NoError(t, sqliteStorage(t, manager).CommitCompaction(ctx, &Summary{
					ID: "summary", SessionID: sessionID, OriginalMessageIDs: []int64{messages[0].ID}, CompactedAt: time.Now(),
				}))
			},
			wantMessages: 2,
		},
		"summary stored": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				require.NoError(t, manager.storage.StoreSummary(ctx, &Summary{ID: "summary", SessionID: sessionID, CompactedAt: time.Now()}))
			},
			wantMessages: 2,
		},
		"message archived": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				messages, err := manager.GetMessages(ctx, sessionID, 0)
				require.NoError(t, err)
				require.NoError(t, manager.storage.ArchiveMessages(ctx, []int64{messages[0].ID}))
			},
			wantMessages: 2,
		},
		"context added": {
			change: func(t *testing.T, manager *Manager, sessionID string) {
				require.NoError(t, manager.AddContext(ctx, sessionID, "file", "stack.yaml", ""))
			},
			wantMessages: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			manager := newContextTestManager(t, t.TempDir(), nil)
			original := createSessionWithMessages(t, manager, "shared")
			checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
			require.NoError(t, manager.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{}))
			sqlite, ok := manager.storage.(*SQLiteStorage)
			require.True(t, ok)
			importing := NewManager(&afterSnapshotStorage{SQLiteStorage: sqlite, afterSnapshot: func(id string) { tt.change(t, manager, id) }},
				manager.projectPath, DefaultMaxSessions, nil)

			_, err := importing.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", OverwriteExisting: true})
			if tt.wantReplaced {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errUtils.ErrAISessionChanged)
			}

			sessions, err := manager.ListSessions(ctx)
			require.NoError(t, err)
			require.Len(t, sessions, 1)
			assert.Equal(t, tt.wantReplaced, sessions[0].ID != original.ID)
			messages, err := manager.GetMessages(ctx, sessions[0].ID, 0)
			require.NoError(t, err)
			assert.Len(t, messages, tt.wantMessages)
		})
	}
}

// sqliteStorage returns the SQLite storage of a manager.
func sqliteStorage(t *testing.T, manager *Manager) *SQLiteStorage {
	t.Helper()
	storage, ok := manager.storage.(*SQLiteStorage)
	require.True(t, ok)
	return storage
}

// TestImportSession_ReplacedSessionDeleted verifies an import fails when the session it replaces was
// deleted after the import selected it.
func TestImportSession_ReplacedSessionDeleted(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	manager := newContextTestManager(t, t.TempDir(), nil)
	createSessionWithMessages(t, manager, "shared")
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	require.NoError(t, manager.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{}))
	sqlite, ok := manager.storage.(*SQLiteStorage)
	require.True(t, ok)
	importing := NewManager(&afterSnapshotStorage{SQLiteStorage: sqlite, afterSnapshot: func(id string) { require.NoError(t, sqlite.DeleteSession(ctx, id)) }},
		manager.projectPath, DefaultMaxSessions, nil)

	_, err := importing.ImportSession(ctx, checkpointPath, ImportOptions{Name: "shared", OverwriteExisting: true})
	require.ErrorIs(t, err, errUtils.ErrAISessionChanged)
	sessions, err := manager.ListSessions(ctx)
	require.NoError(t, err)
	assert.Empty(t, sessions, "the failed import left nothing")
}

// TestImportSession_UnsupportedStorage verifies an import fails on storage that cannot store a
// session in one step, instead of leaving a partial one.
func TestImportSession_UnsupportedStorage(t *testing.T) {
	t.Parallel()

	source := newContextTestManager(t, t.TempDir(), nil)
	createSessionWithMessages(t, source, "shared")
	checkpointPath := filepath.Join(t.TempDir(), "shared.yaml")
	ctx := context.Background()
	require.NoError(t, source.ExportSessionByName(ctx, "shared", checkpointPath, ExportOptions{}))

	target := NewManager(&hookedStorage{Storage: source.storage}, t.TempDir(), DefaultMaxSessions, nil)
	_, err := target.ImportSession(ctx, checkpointPath, ImportOptions{})
	require.ErrorIs(t, err, errUtils.ErrAISessionImportUnsupported)
}

// TestExportImport_MessageProviders verifies a checkpoint carries the provider of each message, and
// that the messages of a checkpoint without providers get the session's.
func TestExportImport_MessageProviders(t *testing.T) {
	for _, name := range []string{"session.json", "session.yaml"} {
		for _, old := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s old %t", name, old), func(t *testing.T) {
				manager := newContextTestManager(t, t.TempDir(), &schema.AtmosConfiguration{})
				ctx := context.Background()
				sess, err := manager.CreateSession(ctx, CreateSessionParams{Name: "providers", Model: "m", Provider: "anthropic"})
				require.NoError(t, err)
				require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleUser, "own"))
				require.NoError(t, manager.SaveMessage(ctx, &Message{SessionID: sess.ID, Role: RoleUser, Content: "fallback", Provider: "openai"}))
				require.NoError(t, manager.AddMessage(ctx, sess.ID, RoleSystem, "notice"))
				want := []string{"anthropic", "openai", ""}
				if old {
					_, err := sqliteDB(t, manager).Exec(`UPDATE messages SET provider = ''`)
					require.NoError(t, err)
					want = []string{"anthropic", "anthropic", ""}
				}

				path := filepath.Join(t.TempDir(), name)
				require.NoError(t, manager.ExportSession(ctx, sess.ID, path, ExportOptions{}))
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, !old, strings.Contains(string(data), "openai"))
				imported, err := manager.ImportSession(ctx, path, ImportOptions{Name: "copy"})
				require.NoError(t, err)

				messages, err := manager.GetMessages(ctx, imported.ID, 0)
				require.NoError(t, err)
				providers := make([]string, 0, len(messages))
				for _, msg := range messages {
					providers = append(providers, msg.Provider)
				}
				assert.Equal(t, want, providers)
			})
		}
	}
}

// TestExtractContext_EmptyProjectInstructions verifies an empty ATMOS.md of the project overrides the
// instructions imported with a session, and that a project without the file uses them.
func TestExtractContext_EmptyProjectInstructions(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	manager := newContextTestManager(t, projectDir, nil)
	ctx := context.Background()
	imported := createSessionWithMessages(t, manager, "imported")
	storeImportedContext(t, manager, imported.ID, &CheckpointContext{ProjectInstructions: "imported"})

	extracted, err := manager.extractContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Equal(t, "imported", extracted.ProjectInstructions)

	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "ATMOS.md"), nil, 0o600))
	extracted, err = manager.extractContext(ctx, imported.ID)
	require.NoError(t, err)
	assert.Empty(t, extracted.ProjectInstructions)
}

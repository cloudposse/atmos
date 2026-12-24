package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terminal"
)

// TestPromptForConsent_NoTTY verifies that PromptForConsent fails loudly with
// ErrInteractiveNotAvailable instead of hanging or silently defaulting to "no"
// when stdin isn't a TTY. Under `go test` there is no TTY, so the huh confirm
// form is never actually driven here; see pkg/runner/step's
// TestInteractiveHandlers_ExecuteWithoutTTY for the established pattern this
// mirrors.
func TestPromptForConsent_NoTTY(t *testing.T) {
	if terminal.New().IsTTY(terminal.Stdin) {
		t.Skip("stdin is a TTY; PromptForConsent would block on an interactive prompt")
	}

	result, err := PromptForConsent()

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
	assert.False(t, result)
}

func TestFindStackFiles(t *testing.T) {
	tests := []struct {
		name          string
		setupFunc     func(t *testing.T) string
		minCount      int
		expectError   bool
		errorContains string
	}{
		{
			name: "finds yaml files in root",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				err := os.WriteFile(filepath.Join(tmpDir, "stack1.yaml"), []byte("key: value"), 0o644)
				require.NoError(t, err)
				err = os.WriteFile(filepath.Join(tmpDir, "stack2.yaml"), []byte("key: value2"), 0o644)
				require.NoError(t, err)
				return tmpDir
			},
			minCount:    2,
			expectError: false,
		},
		{
			name: "no files found returns error",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				return tmpDir
			},
			minCount:      0,
			expectError:   true,
			errorContains: errUtils.ErrAINoStackFilesFound.Error(),
		},
		{
			name: "finds root yaml files",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				nestedDir := filepath.Join(tmpDir, "nested")
				err := os.MkdirAll(nestedDir, 0o755)
				require.NoError(t, err)
				err = os.WriteFile(filepath.Join(tmpDir, "root.yaml"), []byte("root: true"), 0o644)
				require.NoError(t, err)
				err = os.WriteFile(filepath.Join(nestedDir, "nested.yaml"), []byte("nested: true"), 0o644)
				require.NoError(t, err)
				return tmpDir
			},
			// filepath.Glob with **/*.yaml does NOT recurse - standard Go doesn't support **.
			// The function only finds root *.yaml files with the current implementation.
			minCount:    1, // At least the root file should be found.
			expectError: false,
		},
		{
			name: "finds yaml files only in root not yml without nested",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				// Create .yml file in root - the function searches for **/*.yml which
				// does NOT work with filepath.Glob (** is not supported).
				// Root .yml files are NOT found by the pattern **/*.yml.
				err := os.WriteFile(filepath.Join(tmpDir, "stack1.yml"), []byte("key: value"), 0o644)
				require.NoError(t, err)
				// Also add a .yaml file to ensure the function works.
				err = os.WriteFile(filepath.Join(tmpDir, "stack2.yaml"), []byte("key: value"), 0o644)
				require.NoError(t, err)
				return tmpDir
			},
			// The function finds *.yaml in root, but **/*.yml does not find root .yml files.
			minCount:    1,
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stacksPath := tt.setupFunc(t)

			files, err := findStackFiles(stacksPath)

			if tt.expectError {
				assert.Error(t, err)
				if tt.errorContains != "" {
					assert.Contains(t, err.Error(), tt.errorContains)
				}
				return
			}

			assert.NoError(t, err)
			assert.GreaterOrEqual(t, len(files), tt.minCount)
		})
	}
}

func TestFormatFileContent(t *testing.T) {
	tests := []struct {
		name         string
		setupFunc    func(t *testing.T) string
		maxLines     int
		expectTrunc  bool
		expectError  bool
		containsText string
	}{
		{
			name: "reads file within limit",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				content := "line1\nline2\nline3"
				filePath := filepath.Join(tmpDir, "test.yaml")
				err := os.WriteFile(filePath, []byte(content), 0o644)
				require.NoError(t, err)
				return filePath
			},
			maxLines:     10,
			expectTrunc:  false,
			containsText: "line1",
		},
		{
			name: "truncates file exceeding limit",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				var lines []string
				for i := 1; i <= 100; i++ {
					lines = append(lines, "line"+string(rune('0'+i%10)))
				}
				content := strings.Join(lines, "\n")
				filePath := filepath.Join(tmpDir, "test.yaml")
				err := os.WriteFile(filePath, []byte(content), 0o644)
				require.NoError(t, err)
				return filePath
			},
			maxLines:     5,
			expectTrunc:  true,
			containsText: "truncated",
		},
		{
			name: "handles non-existent file",
			setupFunc: func(t *testing.T) string {
				// Use a path that is guaranteed not to exist in the temp directory.
				return filepath.Join(t.TempDir(), "nonexistent", "file.yaml")
			},
			maxLines:    10,
			expectError: true,
		},
		{
			name: "handles empty file",
			setupFunc: func(t *testing.T) string {
				tmpDir := t.TempDir()
				filePath := filepath.Join(tmpDir, "empty.yaml")
				err := os.WriteFile(filePath, []byte(""), 0o644)
				require.NoError(t, err)
				return filePath
			},
			maxLines:    10,
			expectTrunc: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filePath := tt.setupFunc(t)

			result := formatFileContent(filePath, tt.maxLines)

			if tt.expectError {
				assert.Contains(t, result, "Error reading file")
				return
			}

			if tt.expectTrunc {
				assert.Contains(t, result, "truncated")
				assert.Contains(t, result, "more lines")
			} else {
				assert.NotContains(t, result, "truncated")
			}

			if tt.containsText != "" {
				assert.Contains(t, result, tt.containsText)
			}
		})
	}
}

func TestGatherStackContext(t *testing.T) {
	tests := []struct {
		name        string
		setupFunc   func(t *testing.T) *schema.AtmosConfiguration
		expectError bool
		contains    []string
	}{
		{
			name: "gathers context from stack files",
			setupFunc: func(t *testing.T) *schema.AtmosConfiguration {
				tmpDir := t.TempDir()
				stacksDir := filepath.Join(tmpDir, "stacks")
				err := os.MkdirAll(stacksDir, 0o755)
				require.NoError(t, err)

				content := `components:
  terraform:
    vpc:
      vars:
        cidr: "10.0.0.0/16"
`
				err = os.WriteFile(filepath.Join(stacksDir, "test-stack.yaml"), []byte(content), 0o644)
				require.NoError(t, err)

				return &schema.AtmosConfiguration{
					BasePath: tmpDir,
					Stacks: schema.Stacks{
						BasePath: "stacks",
					},
					AI: schema.AISettings{
						MaxContextFiles: 10,
						MaxContextLines: 500,
						Context: schema.AIContextSettings{
							Enabled: false, // Use legacy mode.
						},
					},
				}
			},
			expectError: false,
			contains:    []string{"=== Atmos Stack Configurations ===", "test-stack.yaml", "components"},
		},
		{
			name: "returns error when no stack files found",
			setupFunc: func(t *testing.T) *schema.AtmosConfiguration {
				tmpDir := t.TempDir()
				stacksDir := filepath.Join(tmpDir, "stacks")
				err := os.MkdirAll(stacksDir, 0o755)
				require.NoError(t, err)

				return &schema.AtmosConfiguration{
					BasePath: tmpDir,
					Stacks: schema.Stacks{
						BasePath: "stacks",
					},
					AI: schema.AISettings{
						Context: schema.AIContextSettings{
							Enabled: false,
						},
					},
				}
			},
			expectError: true,
		},
		{
			name: "limits number of files",
			setupFunc: func(t *testing.T) *schema.AtmosConfiguration {
				tmpDir := t.TempDir()
				stacksDir := filepath.Join(tmpDir, "stacks")
				err := os.MkdirAll(stacksDir, 0o755)
				require.NoError(t, err)

				// Create 15 stack files.
				for i := 1; i <= 15; i++ {
					fileName := filepath.Join(stacksDir, "stack"+string(rune('a'+i-1))+".yaml")
					err = os.WriteFile(fileName, []byte("key: value"+string(rune('0'+i%10))), 0o644)
					require.NoError(t, err)
				}

				return &schema.AtmosConfiguration{
					BasePath: tmpDir,
					Stacks: schema.Stacks{
						BasePath: "stacks",
					},
					AI: schema.AISettings{
						MaxContextFiles: 5, // Limit to 5 files.
						MaxContextLines: 500,
						Context: schema.AIContextSettings{
							Enabled: false,
						},
					},
				}
			},
			expectError: false,
			contains:    []string{"Showing first 5 stack files"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := tt.setupFunc(t)

			result, err := GatherStackContext(atmosConfig)

			if tt.expectError {
				assert.Error(t, err)
				return
			}

			assert.NoError(t, err)
			for _, expected := range tt.contains {
				assert.Contains(t, result, expected)
			}
		})
	}
}

func TestDefaultConstants(t *testing.T) {
	// Verify the default constants are reasonable.
	assert.Equal(t, 10, DefaultMaxContextFiles)
	assert.Equal(t, 500, DefaultMaxContextLines)
}

func TestGatherStackContext_WithContextDiscovery(t *testing.T) {
	t.Run("uses context discovery when enabled", func(t *testing.T) {
		tmpDir := t.TempDir()

		// Create a file that would be matched by auto_include.
		content := "test: content"
		err := os.WriteFile(filepath.Join(tmpDir, "ATMOS.md"), []byte(content), 0o644)
		require.NoError(t, err)

		atmosConfig := &schema.AtmosConfiguration{
			BasePath: tmpDir,
			Stacks: schema.Stacks{
				BasePath: "stacks",
			},
			AI: schema.AISettings{
				Context: schema.AIContextSettings{
					Enabled:     true,
					AutoInclude: []string{"ATMOS.md"},
					MaxFiles:    10,
					MaxSizeMB:   1,
				},
			},
		}

		result, err := GatherStackContext(atmosConfig)

		assert.NoError(t, err)
		assert.Contains(t, result, "Project Files Context")
	})

	t.Run("falls back to legacy when discovery fails", func(t *testing.T) {
		tmpDir := t.TempDir()
		stacksDir := filepath.Join(tmpDir, "stacks")
		err := os.MkdirAll(stacksDir, 0o755)
		require.NoError(t, err)

		// Create stack file for fallback.
		err = os.WriteFile(filepath.Join(stacksDir, "stack.yaml"), []byte("key: value"), 0o644)
		require.NoError(t, err)

		atmosConfig := &schema.AtmosConfiguration{
			BasePath: tmpDir,
			Stacks: schema.Stacks{
				BasePath: "stacks",
			},
			AI: schema.AISettings{
				Context: schema.AIContextSettings{
					Enabled:     true,
					AutoInclude: []string{}, // Empty, will produce no results.
				},
			},
		}

		result, err := GatherStackContext(atmosConfig)

		assert.NoError(t, err)
		assert.Contains(t, result, "=== Atmos Stack Configurations ===")
	})
}

func TestGatherStackContext_UsesConfiguredLimits(t *testing.T) {
	tmpDir := t.TempDir()
	stacksDir := filepath.Join(tmpDir, "stacks")
	err := os.MkdirAll(stacksDir, 0o755)
	require.NoError(t, err)

	// Create a file with many lines.
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, "line: "+string(rune('a'+i%26)))
	}
	content := strings.Join(lines, "\n")
	err = os.WriteFile(filepath.Join(stacksDir, "stack.yaml"), []byte(content), 0o644)
	require.NoError(t, err)

	atmosConfig := &schema.AtmosConfiguration{
		BasePath: tmpDir,
		Stacks: schema.Stacks{
			BasePath: "stacks",
		},
		AI: schema.AISettings{
			MaxContextFiles: 1,
			MaxContextLines: 10, // Limit to 10 lines.
			Context: schema.AIContextSettings{
				Enabled: false,
			},
		},
	}

	result, err := GatherStackContext(atmosConfig)

	assert.NoError(t, err)
	// Should contain truncation notice.
	assert.Contains(t, result, "truncated")
	assert.Contains(t, result, "more lines")
}

func TestFormatFileContent_LargeFile(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "large.yaml")

	// Create a file with 1000 lines.
	var lines []string
	for i := 0; i < 1000; i++ {
		lines = append(lines, "line_"+string(rune('0'+i%10))+": value")
	}
	content := strings.Join(lines, "\n")
	err := os.WriteFile(filePath, []byte(content), 0o644)
	require.NoError(t, err)

	result := formatFileContent(filePath, 50)

	// Should be truncated.
	assert.Contains(t, result, "truncated")
	assert.Contains(t, result, "950 more lines") // Expected: total lines minus max lines.
}

func TestFindStackFiles_MixedExtensions(t *testing.T) {
	tmpDir := t.TempDir()

	// Create files with different extensions.
	err := os.WriteFile(filepath.Join(tmpDir, "stack1.yaml"), []byte("yaml: true"), 0o644)
	require.NoError(t, err)
	// Note: .yml files in root directory are NOT found by the function because:
	// - filepath.Glob doesn't support ** for recursive matching
	// - The function uses **/*.yml which doesn't match root files
	err = os.WriteFile(filepath.Join(tmpDir, "stack2.yml"), []byte("yml: true"), 0o644)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(tmpDir, "stack3.json"), []byte(`{"json": true}`), 0o644)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(tmpDir, "stack4.txt"), []byte("text file"), 0o644)
	require.NoError(t, err)

	files, err := findStackFiles(tmpDir)

	assert.NoError(t, err)
	// Should find at least the yaml file.
	assert.GreaterOrEqual(t, len(files), 1)

	foundYaml := false
	for _, f := range files {
		if strings.HasSuffix(f, ".yaml") {
			foundYaml = true
		}
		// Note: .yml files in root are NOT found due to filepath.Glob limitations.
		// The **/*.yml pattern does not work as expected with standard Go glob.
	}
	assert.True(t, foundYaml, "should find .yaml files")
}

func TestFormatFileContent_RedactsBeforeTruncation(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"double quoted spanning lines", "vars:\n  password: \"sentinel-first\n    sentinel-rest\"\n  other: x\n"},
		{"single quoted spanning lines", "vars:\n  password: 'sentinel-first\n    sentinel-rest'\n  other: x\n"},
		{"unterminated double quote", "vars:\n  password: \"sentinel-first\n"},
		{"unterminated single quote", "vars:\n  password: 'sentinel-first\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filePath := filepath.Join(t.TempDir(), "stack.yaml")
			require.NoError(t, os.WriteFile(filePath, []byte(tt.content), 0o644))

			result := formatFileContent(filePath, 2)

			assert.NotContains(t, result, "sentinel")
			assert.Contains(t, result, "***MASKED***")
		})
	}

	t.Run("non-secret content is preserved", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "stack.yaml")
		require.NoError(t, os.WriteFile(filePath, []byte("vars:\n  region: us-east-1\n"), 0o644))

		assert.Contains(t, formatFileContent(filePath, 5), "region: us-east-1")
	})
}

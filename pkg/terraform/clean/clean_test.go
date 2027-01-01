package clean

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// mockStackProcessor implements StackProcessor for testing.
type mockStackProcessor struct {
	processStacksFn                     func(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error)
	executeDescribeStacksFn             func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error)
	getGenerateFilenamesForComponentFn  func(componentSection map[string]any) []string
	collectComponentsDirectoryObjectsFn func(basePath string, componentPaths []string, patterns []string) ([]Directory, error)
	constructVarfileNameFn              func(info *schema.ConfigAndStacksInfo) string
	constructPlanfileNameFn             func(info *schema.ConfigAndStacksInfo) string
	getAllStacksComponentsPathsFn       func(stacksMap map[string]any) []string
}

//nolint:gocritic // hugeParam: interface requires value type for schema.ConfigAndStacksInfo.
func (m *mockStackProcessor) ProcessStacks(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
	if m.processStacksFn != nil {
		return m.processStacksFn(atmosConfig, info)
	}
	return info, nil
}

func (m *mockStackProcessor) ExecuteDescribeStacks(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
	if m.executeDescribeStacksFn != nil {
		return m.executeDescribeStacksFn(atmosConfig, filterByStack, components)
	}
	return map[string]any{}, nil
}

func (m *mockStackProcessor) GetGenerateFilenamesForComponent(componentSection map[string]any) []string {
	if m.getGenerateFilenamesForComponentFn != nil {
		return m.getGenerateFilenamesForComponentFn(componentSection)
	}
	return nil
}

func (m *mockStackProcessor) CollectComponentsDirectoryObjects(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
	if m.collectComponentsDirectoryObjectsFn != nil {
		return m.collectComponentsDirectoryObjectsFn(basePath, componentPaths, patterns)
	}
	return CollectComponentsDirectoryObjects(basePath, componentPaths, patterns)
}

func (m *mockStackProcessor) ConstructTerraformComponentVarfileName(info *schema.ConfigAndStacksInfo) string {
	if m.constructVarfileNameFn != nil {
		return m.constructVarfileNameFn(info)
	}
	return "test.tfvars.json"
}

func (m *mockStackProcessor) ConstructTerraformComponentPlanfileName(info *schema.ConfigAndStacksInfo) string {
	if m.constructPlanfileNameFn != nil {
		return m.constructPlanfileNameFn(info)
	}
	return "test.planfile"
}

func (m *mockStackProcessor) GetAllStacksComponentsPaths(stacksMap map[string]any) []string {
	if m.getAllStacksComponentsPathsFn != nil {
		return m.getAllStacksComponentsPathsFn(stacksMap)
	}
	return GetAllStacksComponentsPaths(stacksMap)
}

// TestNewService tests the service constructor.
func TestNewService(t *testing.T) {
	mock := &mockStackProcessor{}
	service := NewService(mock)
	assert.NotNil(t, service)
	assert.Equal(t, mock, service.processor)
}

// TestService_Execute_NilOptions tests Execute with nil options.
func TestService_Execute_NilOptions(t *testing.T) {
	mock := &mockStackProcessor{}
	service := NewService(mock)

	atmosConfig := &schema.AtmosConfiguration{}
	err := service.Execute(nil, atmosConfig)
	require.Error(t, err)
}

// TestService_Execute_WithComponent tests Execute with a specific component.
func TestService_Execute_WithComponent(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "components", "terraform", "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	mock := &mockStackProcessor{
		processStacksFn: func(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			info.Context.BaseComponent = "vpc"
			info.FinalComponent = "vpc"
			return info, nil
		},
		collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
			// Return empty to simulate nothing to delete.
			return []Directory{}, nil
		},
	}

	service := NewService(mock)

	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: filepath.Join(tempDir, "components", "terraform"),
		Components: schema.Components{
			Terraform: schema.Terraform{},
		},
	}

	opts := &Options{
		Component: "vpc",
		Force:     true, // Skip confirmation
	}

	err := service.Execute(opts, atmosConfig)
	// Should succeed even with no files to delete.
	require.NoError(t, err)
}

// TestBuildCleanPath tests the buildCleanPath method.
func TestBuildCleanPath(t *testing.T) {
	mock := &mockStackProcessor{}
	service := NewService(mock)

	tests := []struct {
		name          string
		info          *schema.ConfigAndStacksInfo
		componentPath string
		expectedPath  string
		expectError   bool
	}{
		{
			name: "Component without stack - has base component",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
				StackFromArg:     "",
				Context: schema.Context{
					BaseComponent: "base-vpc",
				},
			},
			componentPath: string(filepath.Separator) + filepath.Join("path", "to", "components"),
			expectedPath:  string(filepath.Separator) + filepath.Join("path", "to", "components", "base-vpc"),
			expectError:   false,
		},
		{
			name: "Component without stack - no base component",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
				StackFromArg:     "",
				Context:          schema.Context{},
			},
			componentPath: string(filepath.Separator) + filepath.Join("path", "to", "components"),
			expectedPath:  "",
			expectError:   true,
		},
		{
			name: "With stack",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
				StackFromArg:     "dev",
			},
			componentPath: string(filepath.Separator) + filepath.Join("path", "to", "components"),
			expectedPath:  string(filepath.Separator) + filepath.Join("path", "to", "components"),
			expectError:   false,
		},
		{
			name: "No component",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "",
				StackFromArg:     "",
			},
			componentPath: string(filepath.Separator) + filepath.Join("path", "to", "components"),
			expectedPath:  string(filepath.Separator) + filepath.Join("path", "to", "components"),
			expectError:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := service.buildCleanPath(tt.info, tt.componentPath)
			if tt.expectError {
				require.Error(t, err)
				require.ErrorIs(t, err, ErrComponentNotFound)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expectedPath, result)
			}
		})
	}
}

// TestBuildRelativePath tests the buildRelativePath function.
func TestBuildRelativePath(t *testing.T) {
	tests := []struct {
		name          string
		basePath      string
		componentPath string
		baseComponent string
		expectError   bool
		// validateFn allows custom validation for each test case.
		validateFn func(t *testing.T, result string)
	}{
		{
			name:          "Simple relative path",
			basePath:      "/base",
			componentPath: "/base/components/terraform/vpc",
			baseComponent: "",
			expectError:   false,
			validateFn: func(t *testing.T, result string) {
				assert.NotEmpty(t, result)
				// Path should contain the component directory structure.
				assert.Contains(t, result, "vpc")
			},
		},
		{
			name:          "With base component - removes component from path",
			basePath:      "/base",
			componentPath: "/base/components/terraform/vpc",
			baseComponent: "vpc",
			expectError:   false,
			validateFn: func(t *testing.T, result string) {
				assert.NotEmpty(t, result)
				// Base component should be removed from the path.
				assert.NotContains(t, result, "/vpc/")
				assert.NotEqual(t, result, "vpc")
			},
		},
		{
			name:          "Same path",
			basePath:      "/base",
			componentPath: "/base",
			baseComponent: "",
			expectError:   false,
			validateFn: func(t *testing.T, result string) {
				assert.NotEmpty(t, result)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildRelativePath(tt.basePath, tt.componentPath, tt.baseComponent)
			if tt.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				if tt.validateFn != nil {
					tt.validateFn(t, result)
				}
			}
		})
	}
}

// TestInitializeFilesToClear tests the initializeFilesToClear method.
func TestInitializeFilesToClear(t *testing.T) {
	providerOwned := false
	mock := &mockStackProcessor{
		constructVarfileNameFn: func(info *schema.ConfigAndStacksInfo) string {
			return "test-stack.tfvars.json"
		},
		constructPlanfileNameFn: func(info *schema.ConfigAndStacksInfo) string {
			return "test-stack.planfile"
		},
		getGenerateFilenamesForComponentFn: func(componentSection map[string]any) []string {
			return []string{"generated.tf"}
		},
	}
	service := NewService(mock)

	tests := []struct {
		name                string
		info                schema.ConfigAndStacksInfo
		atmosConfig         *schema.AtmosConfiguration
		expectedContains    []string
		expectedNotContains []string
	}{
		{
			name: "No component - default patterns",
			info: schema.ConfigAndStacksInfo{
				ComponentFromArg: "",
			},
			atmosConfig:      &schema.AtmosConfiguration{},
			expectedContains: []string{".terraform", ".terraform.lock.hcl", "*.tfvars.json", "terraform.tfstate.d", "providers_override.tf.json"},
		},
		{
			name: "With component - includes varfile and planfile",
			info: schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
			},
			atmosConfig:      &schema.AtmosConfiguration{},
			expectedContains: []string{".terraform", "test-stack.tfvars.json", "test-stack.planfile", ".terraform.lock.hcl", "providers_override.tf.json"},
		},
		{
			name: "With component - skip lock file",
			info: schema.ConfigAndStacksInfo{
				ComponentFromArg:       "vpc",
				AdditionalArgsAndFlags: []string{SkipTerraformLockFileFlag},
			},
			atmosConfig:         &schema.AtmosConfiguration{},
			expectedContains:    []string{".terraform", "test-stack.tfvars.json", "test-stack.planfile"},
			expectedNotContains: []string{".terraform.lock.hcl"},
		},
		{
			name: "With auto generate backend file",
			info: schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
			},
			atmosConfig: &schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						AutoGenerateBackendFile: true,
					},
				},
			},
			expectedContains: []string{".terraform", "backend.tf.json"},
		},
		{
			name: "Prepared provider backend overrides project default",
			info: schema.ConfigAndStacksInfo{
				ComponentFromArg:      "vpc",
				BackendFileGeneration: &providerOwned,
			},
			atmosConfig:         &schema.AtmosConfiguration{Components: schema.Components{Terraform: schema.Terraform{AutoGenerateBackendFile: true}}},
			expectedNotContains: []string{"backend.tf.json"},
		},
		{
			name: "With auto generate files enabled",
			info: schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
			},
			atmosConfig: &schema.AtmosConfiguration{
				Components: schema.Components{
					Terraform: schema.Terraform{
						AutoGenerateFiles: true,
					},
				},
			},
			expectedContains: []string{".terraform", "generated.tf"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := service.initializeFilesToClear(tt.info, tt.atmosConfig)

			for _, expected := range tt.expectedContains {
				assert.Contains(t, files, expected)
			}
			for _, notExpected := range tt.expectedNotContains {
				assert.NotContains(t, files, notExpected)
			}
		})
	}
}

// TestCountFilesToDelete tests the countFilesToDelete function.
func TestCountFilesToDelete(t *testing.T) {
	tests := []struct {
		name             string
		folders          []Directory
		tfDataDirFolders []Directory
		expected         int
	}{
		{
			name:             "Empty folders",
			folders:          []Directory{},
			tfDataDirFolders: []Directory{},
			expected:         0,
		},
		{
			name: "Single folder with files",
			folders: []Directory{
				{
					Files: []ObjectInfo{
						{Name: "file1"},
						{Name: "file2"},
					},
				},
			},
			tfDataDirFolders: []Directory{},
			expected:         2,
		},
		{
			name: "Multiple folders",
			folders: []Directory{
				{Files: []ObjectInfo{{Name: "file1"}, {Name: "file2"}}},
				{Files: []ObjectInfo{{Name: "file3"}}},
			},
			tfDataDirFolders: []Directory{
				{Files: []ObjectInfo{{Name: "file4"}, {Name: "file5"}}},
			},
			expected: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := countFilesToDelete(tt.folders, tt.tfDataDirFolders)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestBuildConfirmationMessage tests the buildConfirmationMessage function.
func TestBuildConfirmationMessage(t *testing.T) {
	tests := []struct {
		name     string
		info     *schema.ConfigAndStacksInfo
		total    int
		expected string
	}{
		{
			name: "No component - affects all",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "",
			},
			total:    10,
			expected: "This will delete 10 local terraform state files affecting all components",
		},
		{
			name: "Component and stack specified",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
				Component:        "vpc",
				Stack:            "dev",
			},
			total:    5,
			expected: "This will delete 5 local terraform state files for component 'vpc' in stack 'dev'",
		},
		{
			name: "Only component from arg",
			info: &schema.ConfigAndStacksInfo{
				ComponentFromArg: "vpc",
				Component:        "",
				Stack:            "",
			},
			total:    3,
			expected: "This will delete 3 local terraform state files for component 'vpc'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := buildConfirmationMessage(tt.info, tt.total)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestService_getComponentsToClean tests the getComponentsToClean method.
func TestService_getComponentsToClean(t *testing.T) {
	t.Run("With component from arg - uses FinalComponent", func(t *testing.T) {
		mock := &mockStackProcessor{}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "vpc",
			FinalComponent:   "vpc-final",
		}
		atmosConfig := &schema.AtmosConfiguration{}

		paths, err := service.getComponentsToClean(info, atmosConfig)
		require.NoError(t, err)
		assert.Equal(t, []string{"vpc-final"}, paths)
	})

	t.Run("With component from arg - falls back to BaseComponent", func(t *testing.T) {
		mock := &mockStackProcessor{}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "vpc",
			FinalComponent:   "",
			Context: schema.Context{
				BaseComponent: "vpc-base",
			},
		}
		atmosConfig := &schema.AtmosConfiguration{}

		paths, err := service.getComponentsToClean(info, atmosConfig)
		require.NoError(t, err)
		assert.Equal(t, []string{"vpc-base"}, paths)
	})

	t.Run("With component from arg - falls back to ComponentFromArg", func(t *testing.T) {
		mock := &mockStackProcessor{}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "vpc",
			FinalComponent:   "",
			Context:          schema.Context{},
		}
		atmosConfig := &schema.AtmosConfiguration{}

		paths, err := service.getComponentsToClean(info, atmosConfig)
		require.NoError(t, err)
		assert.Equal(t, []string{"vpc"}, paths)
	})

	t.Run("No component - calls ExecuteDescribeStacks", func(t *testing.T) {
		executeDescribeStacksCalled := false
		mock := &mockStackProcessor{
			executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
				executeDescribeStacksCalled = true
				return map[string]any{
					"dev": map[string]any{
						"components": map[string]any{
							"terraform": map[string]any{
								"vpc": map[string]any{
									"component": "vpc",
								},
								"rds": map[string]any{
									"component": "rds",
								},
							},
						},
					},
				}, nil
			},
		}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "",
		}
		atmosConfig := &schema.AtmosConfiguration{}

		paths, err := service.getComponentsToClean(info, atmosConfig)
		require.NoError(t, err)
		assert.True(t, executeDescribeStacksCalled)
		assert.Contains(t, paths, "vpc")
		assert.Contains(t, paths, "rds")
	})

	t.Run("ExecuteDescribeStacks error", func(t *testing.T) {
		mock := &mockStackProcessor{
			executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
				return nil, ErrDescribeStack
			},
		}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "",
		}
		atmosConfig := &schema.AtmosConfiguration{}

		_, err := service.getComponentsToClean(info, atmosConfig)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrDescribeStack)
	})
}

// TestService_HandleSubCommand_NotClean tests HandleSubCommand with non-clean subcommand.
func TestService_HandleSubCommand_NotClean(t *testing.T) {
	mock := &mockStackProcessor{}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand: "plan", // Not "clean"
	}
	atmosConfig := &schema.AtmosConfiguration{}

	err := service.HandleSubCommand(info, "/path", atmosConfig)
	require.NoError(t, err)
}

// TestService_HandleSubCommand_NothingToDelete tests HandleSubCommand when there's nothing to delete.
func TestService_HandleSubCommand_NothingToDelete(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "components", "terraform", "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	mock := &mockStackProcessor{
		executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
			return map[string]any{}, nil
		},
		getAllStacksComponentsPathsFn: func(stacksMap map[string]any) []string {
			return []string{}
		},
		collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
			return []Directory{}, nil
		},
	}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand: "clean",
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: filepath.Join(tempDir, "components", "terraform"),
	}

	err := service.HandleSubCommand(info, componentDir, atmosConfig)
	require.NoError(t, err)
}

// TestService_HandleSubCommand_DryRun tests HandleSubCommand in dry-run mode.
func TestService_HandleSubCommand_DryRun(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	// Create a file to be found.
	lockFile := filepath.Join(componentDir, ".terraform.lock.hcl")
	require.NoError(t, os.WriteFile(lockFile, []byte("lock"), 0o644))

	mock := &mockStackProcessor{
		executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
			return map[string]any{
				"dev": map[string]any{
					"components": map[string]any{
						"terraform": map[string]any{
							"vpc": map[string]any{
								"component": "vpc",
							},
						},
					},
				},
			}, nil
		},
	}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand: "clean",
		DryRun:     true,
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	err := service.HandleSubCommand(info, tempDir, atmosConfig)
	require.NoError(t, err)

	// File should still exist in dry-run mode.
	assert.FileExists(t, lockFile)
}

// TestService_HandleSubCommand_Force tests HandleSubCommand with force flag.
func TestService_HandleSubCommand_Force(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	// Create a file to be deleted.
	lockFile := filepath.Join(componentDir, ".terraform.lock.hcl")
	require.NoError(t, os.WriteFile(lockFile, []byte("lock"), 0o644))

	mock := &mockStackProcessor{
		executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
			return map[string]any{
				"dev": map[string]any{
					"components": map[string]any{
						"terraform": map[string]any{
							"vpc": map[string]any{
								"component": "vpc",
							},
						},
					},
				},
			}, nil
		},
	}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand:             "clean",
		AdditionalArgsAndFlags: []string{ForceFlag},
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	err := service.HandleSubCommand(info, tempDir, atmosConfig)
	require.NoError(t, err)

	// File should be deleted with force flag.
	assert.NoFileExists(t, lockFile)
}

// TestService_collectAllFolders tests the collectAllFolders method.
func TestService_collectAllFolders(t *testing.T) {
	t.Run("With component and stack - includes state folders", func(t *testing.T) {
		tempDir := t.TempDir()
		componentDir := filepath.Join(tempDir, "vpc")
		require.NoError(t, os.MkdirAll(componentDir, 0o755))

		// Create terraform state folder.
		stateFolderDir := filepath.Join(componentDir, "terraform.tfstate.d", "dev-us-west-2")
		require.NoError(t, os.MkdirAll(stateFolderDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(stateFolderDir, "terraform.tfstate"), []byte("state"), 0o644))

		// Create a regular file.
		require.NoError(t, os.WriteFile(filepath.Join(componentDir, ".terraform.lock.hcl"), []byte("lock"), 0o644))

		mock := &mockStackProcessor{
			collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
				return []Directory{
					{
						Name:         "vpc",
						FullPath:     componentDir,
						RelativePath: "vpc",
						Files: []ObjectInfo{
							{
								FullPath:     filepath.Join(componentDir, ".terraform.lock.hcl"),
								RelativePath: ".terraform.lock.hcl",
								Name:         ".terraform.lock.hcl",
								IsDir:        false,
							},
						},
					},
				}, nil
			},
		}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "vpc",
			Component:        "vpc",
			Stack:            "dev-us-west-2",
			FinalComponent:   "vpc",
		}
		atmosConfig := &schema.AtmosConfiguration{
			TerraformDirAbsolutePath: tempDir,
		}

		folders, err := service.collectAllFolders(info, atmosConfig, componentDir, []string{".terraform.lock.hcl"})
		require.NoError(t, err)
		// Should have at least the files from CollectComponentsDirectoryObjects.
		assert.GreaterOrEqual(t, len(folders), 1)
	})

	t.Run("Without component - uses ExecuteDescribeStacks", func(t *testing.T) {
		tempDir := t.TempDir()
		componentDir := filepath.Join(tempDir, "vpc")
		require.NoError(t, os.MkdirAll(componentDir, 0o755))

		mock := &mockStackProcessor{
			executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
				return map[string]any{
					"dev": map[string]any{
						"components": map[string]any{
							"terraform": map[string]any{
								"vpc": map[string]any{
									"component": "vpc",
								},
							},
						},
					},
				}, nil
			},
			collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
				return []Directory{}, nil
			},
		}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "",
		}
		atmosConfig := &schema.AtmosConfiguration{
			TerraformDirAbsolutePath: tempDir,
		}

		folders, err := service.collectAllFolders(info, atmosConfig, tempDir, []string{".terraform"})
		require.NoError(t, err)
		assert.NotNil(t, folders)
	})

	t.Run("Error from getComponentsToClean", func(t *testing.T) {
		mock := &mockStackProcessor{
			executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
				return nil, ErrDescribeStack
			},
		}
		service := NewService(mock)

		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "",
		}
		atmosConfig := &schema.AtmosConfiguration{
			TerraformDirAbsolutePath: t.TempDir(),
		}

		_, err := service.collectAllFolders(info, atmosConfig, t.TempDir(), []string{".terraform"})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrDescribeStack)
	})
}

// TestPrintDryRunOutput tests the printDryRunOutput function.
func TestPrintDryRunOutput(t *testing.T) {
	tempDir := t.TempDir()

	folders := []Directory{
		{
			Name:     "vpc",
			FullPath: filepath.Join(tempDir, "vpc"),
			Files: []ObjectInfo{
				{
					FullPath: filepath.Join(tempDir, "vpc", ".terraform.lock.hcl"),
					Name:     ".terraform.lock.hcl",
				},
			},
		},
	}

	tfDataDirFolders := []Directory{
		{
			Name:     ".terraform",
			FullPath: filepath.Join(tempDir, ".terraform"),
			Files: []ObjectInfo{
				{
					FullPath: filepath.Join(tempDir, ".terraform", "providers"),
					Name:     "providers",
				},
			},
		},
	}

	// Should not panic.
	printDryRunOutput(folders, tfDataDirFolders, tempDir, 2)
}

// TestPrintFolderFiles tests the printFolderFiles function.
func TestPrintFolderFiles(t *testing.T) {
	tempDir := t.TempDir()

	folders := []Directory{
		{
			Name:     "test",
			FullPath: tempDir,
			Files: []ObjectInfo{
				{
					FullPath: filepath.Join(tempDir, "file1.txt"),
					Name:     "file1.txt",
				},
				{
					FullPath: filepath.Join(tempDir, "file2.txt"),
					Name:     "file2.txt",
				},
			},
		},
	}

	// Should not panic.
	printFolderFiles(folders, tempDir)
}

// TestService_Execute_ProcessStacksError tests Execute when ProcessStacks fails.
func TestService_Execute_ProcessStacksError(t *testing.T) {
	mock := &mockStackProcessor{
		processStacksFn: func(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			return info, ErrComponentNotFound
		},
	}
	service := NewService(mock)

	atmosConfig := &schema.AtmosConfiguration{
		TerraformDirAbsolutePath: t.TempDir(),
	}

	opts := &Options{
		Component: "nonexistent",
		Stack:     "dev",
	}

	err := service.Execute(opts, atmosConfig)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrComponentNotFound)
}

// TestService_Execute_WithAllOptions tests Execute with all options enabled.
func TestService_Execute_WithAllOptions(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	mock := &mockStackProcessor{
		processStacksFn: func(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			info.Context.BaseComponent = "vpc"
			return info, nil
		},
		collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
			return []Directory{}, nil
		},
	}
	service := NewService(mock)

	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	opts := &Options{
		Component:    "vpc",
		Stack:        "dev",
		Force:        true,
		Everything:   true,
		SkipLockFile: true,
		DryRun:       false,
	}

	err := service.Execute(opts, atmosConfig)
	require.NoError(t, err)
}

// TestBuildConfirmationMessage_EdgeCases tests edge cases for buildConfirmationMessage.
func TestBuildConfirmationMessage_EdgeCases(t *testing.T) {
	t.Run("Zero files", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "",
		}
		result := buildConfirmationMessage(info, 0)
		assert.Contains(t, result, "0 local terraform state files")
	})

	t.Run("Component with empty stack", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "vpc",
			Component:        "",
			Stack:            "",
		}
		result := buildConfirmationMessage(info, 5)
		assert.Contains(t, result, "component 'vpc'")
	})
}

// TestService_HandleSubCommand_CollectAllFoldersError tests error handling from collectAllFolders.
func TestService_HandleSubCommand_CollectAllFoldersError(t *testing.T) {
	tempDir := t.TempDir()

	mock := &mockStackProcessor{
		executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
			return nil, ErrDescribeStack
		},
	}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand: "clean",
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	err := service.HandleSubCommand(info, tempDir, atmosConfig)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrDescribeStack)
}

// TestService_HandleSubCommand_WithEverythingFlag tests HandleSubCommand with everything flag.
func TestService_HandleSubCommand_WithEverythingFlag(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	// Create terraform state directory.
	stateDir := filepath.Join(componentDir, "terraform.tfstate.d")
	require.NoError(t, os.MkdirAll(stateDir, 0o755))

	mock := &mockStackProcessor{
		executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
			return map[string]any{
				"dev": map[string]any{
					"components": map[string]any{
						"terraform": map[string]any{
							"vpc": map[string]any{
								"component": "vpc",
							},
						},
					},
				},
			}, nil
		},
		collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
			return []Directory{}, nil
		},
	}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand:             "clean",
		AdditionalArgsAndFlags: []string{ForceFlag, EverythingFlag},
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	err := service.HandleSubCommand(info, tempDir, atmosConfig)
	require.NoError(t, err)
}

// TestService_cleanPluginCache tests the cleanPluginCache function.
func TestService_cleanPluginCache(t *testing.T) {
	t.Run("Cache directory does not exist", func(t *testing.T) {
		mock := &mockStackProcessor{}
		service := NewService(mock)

		opts := &Options{
			Cache: true,
			Force: true,
		}
		atmosConfig := &schema.AtmosConfiguration{
			Components: schema.Components{
				Terraform: schema.Terraform{
					PluginCacheDir: filepath.Join(t.TempDir(), "nonexistent"),
				},
			},
		}

		err := service.cleanPluginCache(opts, atmosConfig)
		require.NoError(t, err)
	})

	t.Run("Cache directory exists and is deleted with force", func(t *testing.T) {
		tempDir := t.TempDir()
		cacheDir := filepath.Join(tempDir, "plugins")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		// Create a test file in the cache directory.
		testFile := filepath.Join(cacheDir, "test-provider")
		require.NoError(t, os.WriteFile(testFile, []byte("test"), 0o644))

		mock := &mockStackProcessor{}
		service := NewService(mock)

		opts := &Options{
			Cache: true,
			Force: true,
		}
		atmosConfig := &schema.AtmosConfiguration{
			Components: schema.Components{
				Terraform: schema.Terraform{
					PluginCacheDir: cacheDir,
				},
			},
		}

		err := service.cleanPluginCache(opts, atmosConfig)
		require.NoError(t, err)

		// Verify the cache directory was deleted.
		_, statErr := os.Stat(cacheDir)
		assert.True(t, os.IsNotExist(statErr), "Cache directory should be deleted")
	})

	t.Run("Dry run does not delete", func(t *testing.T) {
		tempDir := t.TempDir()
		cacheDir := filepath.Join(tempDir, "plugins")
		require.NoError(t, os.MkdirAll(cacheDir, 0o755))

		mock := &mockStackProcessor{}
		service := NewService(mock)

		opts := &Options{
			Cache:  true,
			Force:  true,
			DryRun: true,
		}
		atmosConfig := &schema.AtmosConfiguration{
			Components: schema.Components{
				Terraform: schema.Terraform{
					PluginCacheDir: cacheDir,
				},
			},
		}

		err := service.cleanPluginCache(opts, atmosConfig)
		require.NoError(t, err)

		// Verify the cache directory still exists.
		_, statErr := os.Stat(cacheDir)
		assert.NoError(t, statErr, "Cache directory should still exist in dry run mode")
	})
}

// TestService_Execute_WithCacheFlag tests Execute with the Cache flag.
func TestService_Execute_WithCacheFlag(t *testing.T) {
	tempDir := t.TempDir()
	cacheDir := filepath.Join(tempDir, "plugins")
	require.NoError(t, os.MkdirAll(cacheDir, 0o755))

	mock := &mockStackProcessor{}
	service := NewService(mock)

	opts := &Options{
		Cache: true,
		Force: true,
	}
	atmosConfig := &schema.AtmosConfiguration{
		Components: schema.Components{
			Terraform: schema.Terraform{
				PluginCacheDir: cacheDir,
			},
		},
	}

	err := service.Execute(opts, atmosConfig)
	require.NoError(t, err)

	// Verify the cache directory was deleted.
	_, statErr := os.Stat(cacheDir)
	assert.True(t, os.IsNotExist(statErr), "Cache directory should be deleted")
}

// TestService_cleanPluginCache_NoForce tests that without force, non-TTY skips deletion.
func TestService_cleanPluginCache_NoForce(t *testing.T) {
	tempDir := t.TempDir()
	cacheDir := filepath.Join(tempDir, "plugins")
	require.NoError(t, os.MkdirAll(cacheDir, 0o755))

	mock := &mockStackProcessor{}
	service := NewService(mock)

	opts := &Options{
		Cache: true,
		Force: false, // No force, will need confirmation.
	}
	atmosConfig := &schema.AtmosConfiguration{
		Components: schema.Components{
			Terraform: schema.Terraform{
				PluginCacheDir: cacheDir,
			},
		},
	}

	// In non-TTY mode without force, should return ErrInteractiveNotAvailable.
	err := service.cleanPluginCache(opts, atmosConfig)
	// Should either error or return (based on TTY status).
	if err != nil {
		require.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
	}
}

// TestService_HandleSubCommand_BuildCleanPathError tests error from buildCleanPath.
func TestService_HandleSubCommand_BuildCleanPathError(t *testing.T) {
	mock := &mockStackProcessor{}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		SubCommand:       "clean",
		ComponentFromArg: "vpc",
		StackFromArg:     "",               // No stack, will need BaseComponent.
		Context:          schema.Context{}, // Empty context, no BaseComponent.
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 t.TempDir(),
		TerraformDirAbsolutePath: t.TempDir(),
	}

	err := service.HandleSubCommand(info, "/some/path", atmosConfig)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrComponentNotFound)
}

// TestPromptForConfirmation_NonTTY tests promptForConfirmation in non-TTY mode.
func TestPromptForConfirmation_NonTTY(t *testing.T) {
	// In test environment (non-TTY), confirmDeletion should return error.
	confirmed, err := confirmDeletion()
	assert.False(t, confirmed)
	assert.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInteractiveNotAvailable)
}

// TestService_Execute_NoComponent tests Execute without component (everything mode).
func TestService_Execute_NoComponent(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	mock := &mockStackProcessor{
		executeDescribeStacksFn: func(atmosConfig *schema.AtmosConfiguration, filterByStack string, components []string) (map[string]any, error) {
			return map[string]any{}, nil
		},
		collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
			return []Directory{}, nil
		},
	}
	service := NewService(mock)

	opts := &Options{
		Component: "", // No component.
		Force:     true,
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	err := service.Execute(opts, atmosConfig)
	require.NoError(t, err)
}

// TestService_Execute_DryRun tests Execute in dry-run mode.
func TestService_Execute_DryRun(t *testing.T) {
	tempDir := t.TempDir()
	componentDir := filepath.Join(tempDir, "vpc")
	require.NoError(t, os.MkdirAll(componentDir, 0o755))

	// Create a file that would be deleted.
	lockFile := filepath.Join(componentDir, ".terraform.lock.hcl")
	require.NoError(t, os.WriteFile(lockFile, []byte("lock"), 0o644))

	mock := &mockStackProcessor{
		processStacksFn: func(atmosConfig *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			info.Context.BaseComponent = "vpc"
			return info, nil
		},
	}
	service := NewService(mock)

	opts := &Options{
		Component: "vpc",
		DryRun:    true,
		Force:     true,
	}
	atmosConfig := &schema.AtmosConfiguration{
		BasePath:                 tempDir,
		TerraformDirAbsolutePath: tempDir,
	}

	err := service.Execute(opts, atmosConfig)
	require.NoError(t, err)

	// File should still exist in dry-run mode.
	assert.FileExists(t, lockFile)
}

// TestService_collectAllFolders_CollectorError tests error handling from collector.
func TestService_collectAllFolders_CollectorError(t *testing.T) {
	mock := &mockStackProcessor{
		collectComponentsDirectoryObjectsFn: func(basePath string, componentPaths []string, patterns []string) ([]Directory, error) {
			return nil, ErrCollectFiles
		},
	}
	service := NewService(mock)

	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "vpc",
		FinalComponent:   "vpc",
	}
	atmosConfig := &schema.AtmosConfiguration{
		TerraformDirAbsolutePath: t.TempDir(),
	}

	_, err := service.collectAllFolders(info, atmosConfig, t.TempDir(), []string{".terraform"})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrCollectFiles)
}

// TestBuildConfirmationMessage_AllCases tests all branches of buildConfirmationMessage.
func TestBuildConfirmationMessage_AllCases(t *testing.T) {
	// Test default case (none of the conditions match).
	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "vpc",
		Component:        "vpc",
		Stack:            "", // Stack is empty, but ComponentFromArg is set.
	}
	result := buildConfirmationMessage(info, 5)
	assert.Contains(t, result, "component 'vpc'")
}

// TestPromptForConfirmation_WithTFDataDir tests promptForConfirmation with TF_DATA_DIR set.
func TestPromptForConfirmation_WithTFDataDir(t *testing.T) {
	tfDataDirFolders := []Directory{
		{Name: ".custom-terraform"},
	}

	confirmed, err := promptForConfirmation(tfDataDirFolders, ".custom-terraform", "Test message")
	assert.False(t, confirmed)
	assert.Error(t, err) // Non-TTY environment.
}

// TestService_getComponentsToClean_BasePathTrack verifies that clean collects artifacts from the
// track folder selected by the stack-level `components.terraform.base_path`.
func TestService_getComponentsToClean_BasePathTrack(t *testing.T) {
	project := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{
		BasePathAbsolute:         project,
		TerraformDirAbsolutePath: filepath.Join(project, "components", "terraform"),
	}
	track := filepath.Join("components", "terraform", "prod")

	t.Run("component from arg", func(t *testing.T) {
		service := NewService(&mockStackProcessor{})
		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg: "vpc",
			FinalComponent:   "vpc",
			ComponentSection: map[string]any{"base_path": track},
		}
		paths, err := service.getComponentsToClean(info, atmosConfig)
		require.NoError(t, err)
		assert.Equal(t, []string{filepath.Join("prod", "vpc")}, paths)
	})

	t.Run("all components", func(t *testing.T) {
		stacks := map[string]any{
			"prod": map[string]any{"components": map[string]any{"terraform": map[string]any{
				"vpc": map[string]any{"component": "vpc", "base_path": track},
			}}},
			"dev": map[string]any{"components": map[string]any{"terraform": map[string]any{
				"vpc": map[string]any{"component": "vpc"},
			}}},
		}
		service := NewService(&mockStackProcessor{
			executeDescribeStacksFn: func(*schema.AtmosConfiguration, string, []string) (map[string]any, error) {
				return stacks, nil
			},
		})
		paths, err := service.getComponentsToClean(&schema.ConfigAndStacksInfo{}, atmosConfig)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{filepath.Join("prod", "vpc"), "vpc"}, paths)
		// The describe output is not modified.
		prod := stacks["prod"].(map[string]any)["components"].(map[string]any)["terraform"].(map[string]any)["vpc"].(map[string]any)
		assert.Equal(t, "vpc", prod["component"])
	})
}

// TestService_getComponentsToClean_NestedBasePathTrack verifies that a nested `metadata.component`
// under a stack track keeps its nested folder, and that an unrelated component is not touched.
func TestService_getComponentsToClean_NestedBasePathTrack(t *testing.T) {
	project := t.TempDir()
	terraformDir := filepath.Join(project, "components", "terraform")
	atmosConfig := &schema.AtmosConfiguration{
		BasePathAbsolute:         project,
		TerraformDirAbsolutePath: terraformDir,
	}
	track := filepath.Join("components", "terraform", "prod")

	nested := filepath.Join(terraformDir, "prod", "network", "vpc")
	unrelated := filepath.Join(terraformDir, "prod", "vpc")
	for _, dir := range []string{nested, unrelated} {
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "terraform.tfvars.json"), []byte("{}"), 0o600))
	}

	t.Run("component from arg", func(t *testing.T) {
		service := NewService(&mockStackProcessor{})
		info := &schema.ConfigAndStacksInfo{
			ComponentFromArg:      "vpc",
			FinalComponent:        "vpc",
			ComponentFolderPrefix: "prod/network",
			ComponentSection:      map[string]any{"base_path": track},
		}
		paths, err := service.getComponentsToClean(info, atmosConfig)
		require.NoError(t, err)
		require.Equal(t, []string{filepath.Join("prod", "network", "vpc")}, paths)

		folders, err := CollectComponentsDirectoryObjects(terraformDir, paths, []string{"terraform.tfvars.json"})
		require.NoError(t, err)
		require.Len(t, folders, 1)
		assert.Equal(t, nested, folders[0].FullPath)

		// Run the deletion: the nested component's artifact goes, the unrelated one stays.
		deleteFolders(folders, filepath.Join("prod", "network", "vpc"), atmosConfig)
		assert.NoFileExists(t, filepath.Join(nested, "terraform.tfvars.json"))
		assert.FileExists(t, filepath.Join(unrelated, "terraform.tfvars.json"))
	})

	t.Run("all components", func(t *testing.T) {
		stacks := map[string]any{"prod": map[string]any{"components": map[string]any{"terraform": map[string]any{
			"vpc": map[string]any{"component": "network/vpc", "base_path": track},
		}}}}
		service := NewService(&mockStackProcessor{
			executeDescribeStacksFn: func(*schema.AtmosConfiguration, string, []string) (map[string]any, error) {
				return stacks, nil
			},
		})
		paths, err := service.getComponentsToClean(&schema.ConfigAndStacksInfo{}, atmosConfig)
		require.NoError(t, err)
		assert.Equal(t, []string{filepath.Join("prod", "network", "vpc")}, paths)
	})
}

package exec

import (
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	atmosgit "github.com/cloudposse/atmos/pkg/git"
	"github.com/cloudposse/atmos/pkg/pro"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
)

// MockGitRepo is a mock implementation of the git repository.
type MockGitRepo struct {
	mock.Mock
}

func (m *MockGitRepo) GetLocalRepoInfo() (*atmosgit.RepoInfo, error) {
	args := m.Called()
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*atmosgit.RepoInfo), args.Error(1)
}

func (m *MockGitRepo) GetRepoInfo(repo *gogit.Repository) (atmosgit.RepoInfo, error) {
	args := m.Called(repo)
	if args.Get(0) == nil {
		return atmosgit.RepoInfo{}, args.Error(1)
	}
	return args.Get(0).(atmosgit.RepoInfo), args.Error(1)
}

func (m *MockGitRepo) GetCurrentCommitSHA() (string, error) {
	args := m.Called()
	return args.String(0), args.Error(1)
}

// Test helper function to create a test info with pro settings.
func createTestInfo(proEnabled bool) schema.ConfigAndStacksInfo {
	info := schema.ConfigAndStacksInfo{
		Stack:            "test-stack",
		Component:        "test-component",
		ComponentType:    "terraform",
		ComponentFromArg: "test-component",
		SubCommand:       "plan",
	}

	if proEnabled {
		info.ComponentSettingsSection = map[string]interface{}{
			"pro": map[string]interface{}{
				"enabled": true,
			},
		}
	}

	return info
}

func TestShouldUploadStatus(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		info     *schema.ConfigAndStacksInfo
		expected bool
	}{
		{
			name: "should return true for plan command with pro enabled",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "plan",
				ComponentSettingsSection: map[string]interface{}{
					"pro": map[string]interface{}{
						"enabled": true,
					},
				},
			},
			expected: true,
		},
		{
			name: "should return false for plan command with pro disabled",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "plan",
				ComponentSettingsSection: map[string]interface{}{
					"pro": map[string]interface{}{
						"enabled": false,
					},
				},
			},
			expected: false,
		},
		{
			name: "should return false for plan command with no pro settings",
			info: &schema.ConfigAndStacksInfo{
				SubCommand:               "plan",
				ComponentSettingsSection: map[string]interface{}{},
			},
			expected: false,
		},
		{
			name: "should return true for apply command with pro enabled",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "apply",
				ComponentSettingsSection: map[string]interface{}{
					"pro": map[string]interface{}{
						"enabled": true,
					},
				},
			},
			expected: true,
		},
		{
			name: "should return false for destroy command",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "destroy",
				ComponentSettingsSection: map[string]interface{}{
					"pro": map[string]interface{}{
						"enabled": true,
					},
				},
			},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := shouldUploadStatus(&schema.AtmosConfiguration{}, tc.info)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestUploadStatus(t *testing.T) {
	t.Parallel()

	// Create test repo info
	testRepoInfo := &atmosgit.RepoInfo{
		RepoUrl:   "https://github.com/test/repo",
		RepoName:  "repo",
		RepoOwner: "test",
		RepoHost:  "github.com",
	}

	// Test cases — all exit codes now upload.
	testCases := []struct {
		name          string
		exitCode      int
		proEnabled    bool
		expectedError bool
	}{
		{
			name:          "drift detected (exit code 2)",
			exitCode:      2,
			proEnabled:    true,
			expectedError: false,
		},
		{
			name:          "no drift (exit code 0)",
			exitCode:      0,
			proEnabled:    true,
			expectedError: false,
		},
		{
			name:          "error exit code",
			exitCode:      1,
			proEnabled:    true,
			expectedError: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockProClient := pro.NewMockAtmosProAPIClientInterface(ctrl)
			mockGitRepo := new(MockGitRepo)

			info := createTestInfo(tc.proEnabled)

			// All exit codes now upload.
			mockGitRepo.On("GetLocalRepoInfo").Return(testRepoInfo, nil)
			mockGitRepo.On("GetCurrentCommitSHA").Return("abc123def456", nil)
			mockProClient.EXPECT().UploadInstanceStatus(gomock.Cond(func(x any) bool {
				dto, ok := x.(*dtos.InstanceStatusUploadRequest)
				return ok && dto.Command == "plan" && dto.ExitCode == tc.exitCode
			})).Return(nil)

			err := uploadStatus(&info, tc.exitCode, mockProClient, mockGitRepo)

			if tc.expectedError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}

			mockGitRepo.AssertExpectations(t)
		})
	}
}

// TestUploadStatusReportsFullComponentName is the regression test for GitHub
// issue #3102: for a nested (slash-containing) logical component name,
// uploadStatus must report the DTO's Component as the full logical name
// (info.ComponentFromArg), never the truncated working-directory leaf
// (info.Component) that ProcessStacks splits off for path resolution. A
// flat-name control case guards that unaffected components keep reporting
// the same value they always have.
func TestUploadStatusReportsFullComponentName(t *testing.T) {
	t.Parallel()

	testRepoInfo := &atmosgit.RepoInfo{
		RepoUrl:   "https://github.com/test/repo",
		RepoName:  "repo",
		RepoOwner: "test",
		RepoHost:  "github.com",
	}

	testCases := []struct {
		name              string
		componentFromArg  string
		truncatedLeaf     string
		expectedComponent string
	}{
		{
			name:              "nested component name reports full logical name",
			componentFromArg:  "foo/bar/baz",
			truncatedLeaf:     "baz",
			expectedComponent: "foo/bar/baz",
		},
		{
			name:              "flat component name is unaffected",
			componentFromArg:  "vpc",
			truncatedLeaf:     "vpc",
			expectedComponent: "vpc",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockProClient := pro.NewMockAtmosProAPIClientInterface(ctrl)
			mockGitRepo := new(MockGitRepo)

			info := &schema.ConfigAndStacksInfo{
				Stack:            "plat-use2-dev",
				Component:        tc.truncatedLeaf,
				ComponentFromArg: tc.componentFromArg,
				ComponentType:    "terraform",
				SubCommand:       "plan",
			}

			mockGitRepo.On("GetLocalRepoInfo").Return(testRepoInfo, nil)
			mockGitRepo.On("GetCurrentCommitSHA").Return("abc123def456", nil)

			var captured *dtos.InstanceStatusUploadRequest
			mockProClient.EXPECT().UploadInstanceStatus(gomock.Cond(func(x any) bool {
				dto, ok := x.(*dtos.InstanceStatusUploadRequest)
				if ok {
					captured = dto
				}
				return ok
			})).Return(nil)

			err := uploadStatus(info, 0, mockProClient, mockGitRepo)
			assert.NoError(t, err)

			require.NotNil(t, captured)
			assert.Equal(t, tc.expectedComponent, captured.Component)

			mockGitRepo.AssertExpectations(t)
		})
	}
}

// TestProLockCmdArgs tests the ProLockCmdArgs struct.
func TestProLockCmdArgs(t *testing.T) {
	t.Parallel()

	t.Run("creates lock args with all fields", func(t *testing.T) {
		t.Parallel()
		args := ProLockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "vpc",
				Stack:     "dev",
			},
			LockMessage: "Test lock",
			LockTTL:     30,
		}

		assert.Equal(t, "vpc", args.Component)
		assert.Equal(t, "dev", args.Stack)
		assert.Equal(t, "Test lock", args.LockMessage)
		assert.Equal(t, int32(30), args.LockTTL)
	})
}

// TestProUnlockCmdArgs tests the ProUnlockCmdArgs struct.
func TestProUnlockCmdArgs(t *testing.T) {
	t.Parallel()

	t.Run("creates unlock args with required fields", func(t *testing.T) {
		t.Parallel()
		args := ProUnlockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "vpc",
				Stack:     "dev",
			},
		}

		assert.Equal(t, "vpc", args.Component)
		assert.Equal(t, "dev", args.Stack)
	})
}

// TestUploadStatusWithDifferentExitCodes tests upload behavior with various exit codes.
func TestUploadStatusWithDifferentExitCodes(t *testing.T) {
	t.Parallel()

	testRepoInfo := &atmosgit.RepoInfo{
		RepoUrl:   "https://github.com/test/repo",
		RepoName:  "repo",
		RepoOwner: "test",
		RepoHost:  "github.com",
	}

	testCases := []struct {
		name     string
		exitCode int
	}{
		{
			name:     "exit code 0 - no changes",
			exitCode: 0,
		},
		{
			name:     "exit code 1 - error",
			exitCode: 1,
		},
		{
			name:     "exit code 2 - changes detected",
			exitCode: 2,
		},
		{
			name:     "exit code 3 - unknown",
			exitCode: 3,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			mockProClient := pro.NewMockAtmosProAPIClientInterface(ctrl)
			mockGitRepo := new(MockGitRepo)

			info := createTestInfo(true)

			// All exit codes now upload with raw command + exit_code.
			mockGitRepo.On("GetLocalRepoInfo").Return(testRepoInfo, nil)
			mockGitRepo.On("GetCurrentCommitSHA").Return("abc123", nil)
			mockProClient.EXPECT().UploadInstanceStatus(gomock.Cond(func(x any) bool {
				dto, ok := x.(*dtos.InstanceStatusUploadRequest)
				return ok && dto.Command == "plan" && dto.ExitCode == tc.exitCode
			})).Return(nil)

			err := uploadStatus(&info, tc.exitCode, mockProClient, mockGitRepo)
			assert.NoError(t, err)

			mockGitRepo.AssertExpectations(t)
		})
	}
}

// TestUploadStatusWithGitErrors tests error handling when git operations fail.
func TestUploadStatusWithGitErrors(t *testing.T) {
	t.Parallel()

	t.Run("handles git repo info error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		mockProClient := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGitRepo := new(MockGitRepo)

		info := createTestInfo(true)

		// Simulate git error
		mockGitRepo.On("GetLocalRepoInfo").Return(nil, assert.AnError)

		err := uploadStatus(&info, 2, mockProClient, mockGitRepo)
		assert.Error(t, err)

		mockGitRepo.AssertExpectations(t)
	})

	t.Run("continues when git SHA fails", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		mockProClient := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGitRepo := new(MockGitRepo)

		info := createTestInfo(true)

		testRepoInfo := &atmosgit.RepoInfo{
			RepoUrl:   "https://github.com/test/repo",
			RepoName:  "repo",
			RepoOwner: "test",
			RepoHost:  "github.com",
		}

		// Git SHA can fail but upload should continue
		mockGitRepo.On("GetLocalRepoInfo").Return(testRepoInfo, nil)
		mockGitRepo.On("GetCurrentCommitSHA").Return("", assert.AnError)
		mockProClient.EXPECT().UploadInstanceStatus(gomock.AssignableToTypeOf(&dtos.InstanceStatusUploadRequest{})).Return(nil)

		err := uploadStatus(&info, 2, mockProClient, mockGitRepo)
		assert.NoError(t, err)

		mockGitRepo.AssertExpectations(t)
	})
}

// TestUploadStatusDTO tests the DTO creation for instance status upload.
func TestUploadStatusDTO(t *testing.T) {
	t.Parallel()

	t.Run("creates DTO with correct fields", func(t *testing.T) {
		t.Parallel()
		dto := dtos.InstanceStatusUploadRequest{
			AtmosProRunID: "run-123",
			GitSHA:        "abc123def456",
			RepoURL:       "https://github.com/test/repo",
			RepoName:      "repo",
			RepoOwner:     "test",
			RepoHost:      "github.com",
			Stack:         "dev",
			Component:     "vpc",
			Command:       "plan",
			ExitCode:      2,
		}

		assert.Equal(t, "run-123", dto.AtmosProRunID)
		assert.Equal(t, "abc123def456", dto.GitSHA)
		assert.Equal(t, "https://github.com/test/repo", dto.RepoURL)
		assert.Equal(t, "repo", dto.RepoName)
		assert.Equal(t, "test", dto.RepoOwner)
		assert.Equal(t, "github.com", dto.RepoHost)
		assert.Equal(t, "dev", dto.Stack)
		assert.Equal(t, "vpc", dto.Component)
		assert.Equal(t, "plan", dto.Command)
		assert.Equal(t, 2, dto.ExitCode)
	})
}

// TestShouldUploadStatusEdgeCases tests edge cases for shouldUploadStatus.
func TestShouldUploadStatusEdgeCases(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		info     *schema.ConfigAndStacksInfo
		expected bool
	}{
		{
			name: "nil component settings section",
			info: &schema.ConfigAndStacksInfo{
				SubCommand:               "plan",
				ComponentSettingsSection: nil,
			},
			expected: false,
		},
		{
			name: "pro settings not a map",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "plan",
				ComponentSettingsSection: map[string]interface{}{
					"pro": "invalid",
				},
			},
			expected: false,
		},
		{
			// Only an explicit boolean false disables a present pro block.
			name: "enabled setting not a bool",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "plan",
				ComponentSettingsSection: map[string]interface{}{
					"pro": map[string]interface{}{
						"enabled": "true",
					},
				},
			},
			expected: true,
		},
		{
			name: "empty subcommand",
			info: &schema.ConfigAndStacksInfo{
				SubCommand: "",
				ComponentSettingsSection: map[string]interface{}{
					"pro": map[string]interface{}{
						"enabled": true,
					},
				},
			},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := shouldUploadStatus(&schema.AtmosConfiguration{}, tc.info)
			assert.Equal(t, tc.expected, result)
		})
	}
}

// TestLockKeyFormat tests the format of the lock key.
func TestLockKeyFormat(t *testing.T) {
	t.Parallel()

	t.Run("creates correct lock key format", func(t *testing.T) {
		t.Parallel()
		owner := "cloudposse"
		repoName := "infra"
		stack := "dev"
		component := "vpc"

		expectedKey := "cloudposse/infra/dev/vpc"
		actualKey := owner + "/" + repoName + "/" + stack + "/" + component

		assert.Equal(t, expectedKey, actualKey)
	})
}

// TestProLockUnlockCmdArgs tests the ProLockUnlockCmdArgs struct.
func TestProLockUnlockCmdArgs(t *testing.T) {
	t.Parallel()

	t.Run("creates lock/unlock args with required fields", func(t *testing.T) {
		t.Parallel()
		args := ProLockUnlockCmdArgs{
			Component: "vpc",
			Stack:     "dev",
		}

		assert.Equal(t, "vpc", args.Component)
		assert.Equal(t, "dev", args.Stack)
	})
}

// TestLockStackRequest tests the LockStackRequest DTO.
func TestLockStackRequest(t *testing.T) {
	t.Parallel()

	t.Run("creates lock request with all fields", func(t *testing.T) {
		t.Parallel()
		dto := dtos.LockStackRequest{
			Key:         "owner/repo/stack/component",
			TTL:         30,
			LockMessage: "Locked by user",
			Properties:  nil,
		}

		assert.Equal(t, "owner/repo/stack/component", dto.Key)
		assert.Equal(t, int32(30), dto.TTL)
		assert.Equal(t, "Locked by user", dto.LockMessage)
		assert.Nil(t, dto.Properties)
	})
}

// TestUnlockStackRequest tests the UnlockStackRequest DTO.
func TestUnlockStackRequest(t *testing.T) {
	t.Parallel()

	t.Run("creates unlock request with key", func(t *testing.T) {
		t.Parallel()
		dto := dtos.UnlockStackRequest{
			Key: "owner/repo/stack/component",
		}

		assert.Equal(t, "owner/repo/stack/component", dto.Key)
	})
}

// TestExecuteProLock tests the executeProLock function with mocked dependencies.
//
// Not parallel: executeProLock writes through the process-global UI writer
// (ui.Writeln/ui.Successf -> pkg/terminal -> pkg/io's shared context buffer),
// so running this alongside TestExecuteProUnlock's subtests under
// t.Parallel() raced on that shared buffer (race job, shard 3/4, run
// 34726125072). There's no per-test UI/IO isolation seam elsewhere in
// internal/exec's tests to swap in instead, so keep this test (and its
// subtests) serial.
func TestExecuteProLock(t *testing.T) {
	t.Run("successfully locks stack and shows checkmark", func(t *testing.T) {
		// Create mocks
		ctrl := gomock.NewController(t)
		mockAPI := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGit := new(MockGitRepo)

		// Setup mock expectations
		mockGit.On("GetLocalRepoInfo").Return(&atmosgit.RepoInfo{
			RepoOwner: "test-owner",
			RepoName:  "test-repo",
		}, nil)

		mockAPI.EXPECT().LockStack(gomock.Cond(func(x any) bool {
			req, ok := x.(*dtos.LockStackRequest)
			return ok && req.Key == "test-owner/test-repo/test-stack/test-component" &&
				req.TTL == 30 &&
				req.LockMessage == "Test lock"
		})).Return(dtos.LockStackResponse{
			Data: struct {
				ID          string    `json:"id,omitempty"`
				WorkspaceId string    `json:"workspaceId,omitempty"`
				Key         string    `json:"key,omitempty"`
				LockMessage string    `json:"lockMessage,omitempty"`
				ExpiresAt   time.Time `json:"expiresAt,omitempty"`
				CreatedAt   time.Time `json:"createdAt,omitempty"`
				UpdatedAt   time.Time `json:"updatedAt,omitempty"`
				DeletedAt   time.Time `json:"deletedAt,omitempty"`
			}{
				Key: "test-owner/test-repo/test-stack/test-component",
			},
		}, nil)

		// Create test args
		args := ProLockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "test-component",
				Stack:     "test-stack",
			},
			LockTTL:     30,
			LockMessage: "Test lock",
		}

		// Execute
		err := executeProLock(&args, mockAPI, mockGit)

		// Verify
		assert.NoError(t, err)
		mockGit.AssertExpectations(t)
	})

	t.Run("returns error when git repo info fails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		mockAPI := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGit := new(MockGitRepo)

		mockGit.On("GetLocalRepoInfo").Return(nil, assert.AnError)

		args := ProLockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "test-component",
				Stack:     "test-stack",
			},
			LockTTL:     30,
			LockMessage: "Test lock",
		}

		err := executeProLock(&args, mockAPI, mockGit)

		assert.Error(t, err)
		mockGit.AssertExpectations(t)
	})

	t.Run("returns error when API lock fails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		mockAPI := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGit := new(MockGitRepo)

		mockGit.On("GetLocalRepoInfo").Return(&atmosgit.RepoInfo{
			RepoOwner: "test-owner",
			RepoName:  "test-repo",
		}, nil)

		mockAPI.EXPECT().LockStack(gomock.Any()).Return(dtos.LockStackResponse{}, assert.AnError)

		args := ProLockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "test-component",
				Stack:     "test-stack",
			},
			LockTTL:     30,
			LockMessage: "Test lock",
		}

		err := executeProLock(&args, mockAPI, mockGit)

		assert.Error(t, err)
		mockGit.AssertExpectations(t)
	})
}

// TestExecuteProUnlock tests the executeProUnlock function with mocked dependencies.
//
// Not parallel: see the comment on TestExecuteProLock -- executeProUnlock
// writes through the same process-global UI writer, and running both tests'
// subtests concurrently under t.Parallel() raced on it.
func TestExecuteProUnlock(t *testing.T) {
	t.Run("successfully unlocks stack and shows checkmark", func(t *testing.T) {
		// Create mocks
		ctrl := gomock.NewController(t)
		mockAPI := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGit := new(MockGitRepo)

		// Setup mock expectations
		mockGit.On("GetLocalRepoInfo").Return(&atmosgit.RepoInfo{
			RepoOwner: "test-owner",
			RepoName:  "test-repo",
		}, nil)

		mockAPI.EXPECT().UnlockStack(gomock.Cond(func(x any) bool {
			req, ok := x.(*dtos.UnlockStackRequest)
			return ok && req.Key == "test-owner/test-repo/test-stack/test-component"
		})).Return(dtos.UnlockStackResponse{}, nil)

		// Create test args
		args := ProUnlockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "test-component",
				Stack:     "test-stack",
			},
		}

		// Execute
		err := executeProUnlock(&args, mockAPI, mockGit)

		// Verify
		assert.NoError(t, err)
		mockGit.AssertExpectations(t)
	})

	t.Run("returns error when git repo info fails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		mockAPI := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGit := new(MockGitRepo)

		mockGit.On("GetLocalRepoInfo").Return(nil, assert.AnError)

		args := ProUnlockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "test-component",
				Stack:     "test-stack",
			},
		}

		err := executeProUnlock(&args, mockAPI, mockGit)

		assert.Error(t, err)
		mockGit.AssertExpectations(t)
	})

	t.Run("returns error when API unlock fails", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		mockAPI := pro.NewMockAtmosProAPIClientInterface(ctrl)
		mockGit := new(MockGitRepo)

		mockGit.On("GetLocalRepoInfo").Return(&atmosgit.RepoInfo{
			RepoOwner: "test-owner",
			RepoName:  "test-repo",
		}, nil)

		mockAPI.EXPECT().UnlockStack(gomock.Any()).Return(dtos.UnlockStackResponse{}, assert.AnError)

		args := ProUnlockCmdArgs{
			ProLockUnlockCmdArgs: ProLockUnlockCmdArgs{
				Component: "test-component",
				Stack:     "test-stack",
			},
		}

		err := executeProUnlock(&args, mockAPI, mockGit)

		assert.Error(t, err)
		mockGit.AssertExpectations(t)
	})
}

// TestShouldUploadStatusProBlockEdition verifies the edition transition for a `settings.pro`
// block: current editions treat a present block as enabled unless `enabled: false`, and editions
// pinned before the transition keep requiring an explicit `enabled: true`.
func TestShouldUploadStatusProBlockEdition(t *testing.T) {
	t.Parallel()

	blockOnly := map[string]interface{}{"pro": map[string]interface{}{"drift_detection": map[string]interface{}{"enabled": true}}}
	explicitTrue := map[string]interface{}{"pro": map[string]interface{}{"enabled": true}}
	explicitFalse := map[string]interface{}{"pro": map[string]interface{}{"enabled": false}}
	stringTrue := map[string]interface{}{"pro": map[string]interface{}{"enabled": "true"}}

	testCases := []struct {
		name     string
		edition  string
		settings map[string]interface{}
		expected bool
	}{
		{name: "unpinned block without enabled uploads", edition: "", settings: blockOnly, expected: true},
		{name: "pin on transition date block without enabled uploads", edition: "2026-12-14", settings: blockOnly, expected: true},
		{name: "pin before transition block without enabled does not upload", edition: "2026-12-13", settings: blockOnly, expected: false},
		{name: "pin before transition explicit true uploads", edition: "2026-12-13", settings: explicitTrue, expected: true},
		{name: "pin before transition string true does not upload", edition: "2026-12-13", settings: stringTrue, expected: false},
		{name: "unpinned explicit false does not upload", edition: "", settings: explicitFalse, expected: false},
		{name: "pin before transition explicit false does not upload", edition: "2026-12-13", settings: explicitFalse, expected: false},
		{name: "unpinned no pro block does not upload", edition: "", settings: map[string]interface{}{}, expected: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			info := &schema.ConfigAndStacksInfo{SubCommand: "plan", ComponentSettingsSection: tc.settings}
			assert.Equal(t, tc.expected, shouldUploadStatus(&schema.AtmosConfiguration{Edition: tc.edition}, info))
		})
	}

	t.Run("nil configuration uses the current behavior", func(t *testing.T) {
		t.Parallel()

		info := &schema.ConfigAndStacksInfo{SubCommand: "plan", ComponentSettingsSection: blockOnly}
		assert.True(t, shouldUploadStatus(nil, info))
	})

	t.Run("invalid pin uses the current behavior", func(t *testing.T) {
		t.Parallel()

		info := &schema.ConfigAndStacksInfo{SubCommand: "plan", ComponentSettingsSection: blockOnly}
		assert.True(t, shouldUploadStatus(&schema.AtmosConfiguration{Edition: "not-a-date"}, info))
	})
}

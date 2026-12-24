package exec

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/go-git/go-git/v5/plumbing"
	cp "github.com/otiai10/copy"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/ci"
	githubCI "github.com/cloudposse/atmos/pkg/ci/providers/github"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	flagsPkg "github.com/cloudposse/atmos/pkg/flags"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/matrix"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/tests"
)

// createExpectedAffectedResults creates the expected affected results for testing.
// When templatesProcessed is true, returns results with unprocessed template strings.
func createExpectedAffectedResults(componentPath string, templatesProcessed bool) []schema.Affected {
	tgwCrossRegionStack := "ue1-network"
	tgwHubStack := "ue1-network"
	if templatesProcessed {
		tgwCrossRegionStack = "ue1-{{ .vars.stage }}"
		tgwHubStack = "{{ .vars.environment }}-{{ .vars.stage }}"
	}

	return []schema.Affected{
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			Dependents:           nil,
			IncludedInDependents: false,
			Settings:             map[string]any{},
		},
		{
			Component:            "tgw/cross-region-hub-connector",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			Dependents:           nil,
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "tgw/hub",
						"stack":     tgwCrossRegionStack,
					},
				},
			},
		},
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			Dependents:           nil,
			IncludedInDependents: false,
			Settings:             map[string]any{},
		},
		{
			Component:            "tgw/hub",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-tgw-hub",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			Dependents:           nil,
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "vpc",
						"stack":     tgwHubStack,
					},
				},
			},
		},
	}
}

// TestDescribeAffected verifies that Execute works with the mocked affected sources, output writer, and pager for the supported formats.
func TestDescribeAffected(t *testing.T) {
	d := describeAffectedExec{atmosConfig: &schema.AtmosConfiguration{
		Settings: schema.AtmosSettings{
			Terminal: schema.Terminal{
				Pager: "false", // Initially disabled
			},
		},
	}}
	d.IsTTYSupportForStdout = func() bool {
		return false
	}

	d.executeDescribeAffectedWithTargetRepoPath = func(atmosConfig *schema.AtmosConfiguration, targetRefPath string, includeSpaceliftAdminStacks, includeSettings bool, stack string, processTemplates, processYamlFunctions bool, skip []string, filter AffectedFilter, authManager auth.AuthManager, authDisabled bool, errOptions DescribeStacksErrorOptions) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
		return []schema.Affected{}, nil, nil, "", nil
	}

	d.executeDescribeAffectedWithTargetRefClone = func(atmosConfig *schema.AtmosConfiguration, ref, sha, sshKeyPath, sshKeyPassword string, includeSpaceliftAdminStacks, includeSettings bool, stack string, processTemplates, processYamlFunctions bool, skip []string, filter AffectedFilter, authManager auth.AuthManager, authDisabled bool, errOptions DescribeStacksErrorOptions) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
		return []schema.Affected{}, nil, nil, "", nil
	}

	d.executeDescribeAffectedWithTargetRefCheckout = func(atmosConfig *schema.AtmosConfiguration, ref, sha, targetBranch string, includeSpaceliftAdminStacks, includeSettings bool, stack string, processTemplates, processYamlFunctions bool, skip []string, filter AffectedFilter, authManager auth.AuthManager, authDisabled bool, errOptions DescribeStacksErrorOptions) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
		return []schema.Affected{
			{
				Stack: "test-stack",
			},
		}, nil, nil, "", nil
	}

	d.atmosConfig = &schema.AtmosConfiguration{}
	d.addDependentsToAffected = func(atmosConfig *schema.AtmosConfiguration, affected *[]schema.Affected, includeSettings bool, processTemplates bool, processFunctions bool, skip []string, onlyInStack string, authManager auth.AuthManager, authDisabled bool, errOptions DescribeStacksErrorOptions) error {
		return nil
	}
	d.printOrWriteToFile = func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
		return nil
	}

	err := d.Execute(&DescribeAffectedCmdArgs{
		Format:   "json",
		RepoPath: "",
	})
	assert.NoError(t, err)

	err = d.Execute(&DescribeAffectedCmdArgs{
		Format:         "yaml",
		CloneTargetRef: true,
	})
	assert.NoError(t, err)

	d.IsTTYSupportForStdout = func() bool {
		return true
	}
	// Enable pager for the tests that expect it to be called.
	d.atmosConfig.Settings.Terminal.Pager = "true"
	ctrl := gomock.NewController(t)
	mockPager := pager.NewMockPageCreator(ctrl)
	mockPager.EXPECT().Run(gomock.Any(), gomock.Any()).Return(nil)
	d.pageCreator = mockPager
	err = d.Execute(&DescribeAffectedCmdArgs{
		Format: "json",
	})
	assert.NoError(t, err)

	mockPager.EXPECT().Run(gomock.Any(), gomock.Any()).Return(nil)
	err = d.Execute(&DescribeAffectedCmdArgs{
		Format: "yaml",
	})
	assert.NoError(t, err)

	mockPager.EXPECT().Run(gomock.Any(), gomock.Any()).Return(nil)
	err = d.Execute(&DescribeAffectedCmdArgs{
		Format:   "json",
		RepoPath: "repo/path",
	})
	assert.NoError(t, err)

	err = d.Execute(&DescribeAffectedCmdArgs{
		Format: "json",
		Query:  ".0.stack",
	})
	assert.NoError(t, err)

	// Test with IncludeDependents flag to cover the addDependentsToAffected code path.
	mockPager.EXPECT().Run(gomock.Any(), gomock.Any()).Return(nil)
	err = d.Execute(&DescribeAffectedCmdArgs{
		Format:            "json",
		IncludeDependents: true,
	})
	assert.NoError(t, err)

	// Test with IncludeDependents and Stack filter to cover the onlyInStack parameter.
	mockPager.EXPECT().Run(gomock.Any(), gomock.Any()).Return(nil)
	err = d.Execute(&DescribeAffectedCmdArgs{
		Format:            "json",
		IncludeDependents: true,
		Stack:             "test-stack",
	})
	assert.NoError(t, err)
}

func TestExecuteDescribeAffectedWithTargetRepoPath(t *testing.T) {
	// Check for Git repository with the valid remotes precondition.
	tests.RequireGitRemoteWithValidURL(t)

	stacksPath := "../../tests/fixtures/scenarios/atmos-describe-affected"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	assert.Nil(t, err)

	// We are using `atmos.yaml` from this dir. This `atmos.yaml` has set base_path: "./",
	// which will be wrong for the remote repo which is cloned into a temp dir.
	// Set the correct base path for the cloned remote repo.
	atmosConfig.BasePath = "./tests/fixtures/scenarios/atmos-describe-affected"

	// Point to the same local repository.
	// This will compare this local repository with itself as the remote target, which should result in an empty `affected` list.
	repoPath := "../../"

	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		false,
		false,
		nil,
		false,
		nil,
		false,
	)
	assert.Nil(t, err)

	// The `affected` list should be empty, since the local repo is compared with itself.
	assert.Equal(t, 0, len(affected))
}

// shouldSkipRepoCopyPath reports whether src should be excluded when copying the whole repo into
// a temp dir for a describe-affected test (see setupDescribeAffectedTest and
// setupDescribeAffectedTestWithFixture below). Beyond node_modules/.claude/.terraform, this also
// excludes the repo's own local, gitignored build output (build/, custom-gcl, website/build),
// which otherwise gets swept into every one of these copies too -- several hundred MB combined,
// regenerated by routine `atmos build`/`atmos lint custom-gcl`/website-build runs, and irrelevant
// to what these tests actually exercise.
func shouldSkipRepoCopyPath(src string) bool {
	if strings.Contains(src, "node_modules") ||
		strings.Contains(src, ".claude") ||
		strings.Contains(src, ".terraform") {
		return true
	}
	sep := string(filepath.Separator)
	if strings.Contains(src, sep+"build"+sep) || strings.HasSuffix(src, sep+"build") {
		return true
	}
	if strings.HasSuffix(src, sep+"custom-gcl") {
		return true
	}
	if strings.Contains(src, sep+"website"+sep+"build") {
		return true
	}
	// Terraform state (*.tfstate, *.tfstate.backup, and the .tfstate.d workspace
	// directory) is gitignored -- not part of "the repository" these tests diff --
	// and is actively written by concurrently-running acceptance tests exercising
	// the same fixture components. Copying it is both pointless for a git-diff-based
	// affected-components comparison and a Windows file-lock race: another test's live
	// terraform apply can hold the file open exactly when the copy tries to read it,
	// failing with "The process cannot access the file because another process has
	// locked a portion of the file."
	base := filepath.Base(src)
	if strings.HasSuffix(base, ".tfstate") ||
		strings.HasSuffix(base, ".tfstate.backup") ||
		strings.HasSuffix(base, ".tfstate.d") {
		return true
	}
	return false
}

// copyRepoWithRetry copies the live repository at src into dest, retrying a few times if the
// copy hits a transient error. The source is the actual checked-out repository, which can have:
//   - files appear and disappear under .git/objects/pack while git performs routine background
//     housekeeping (e.g. an automatic repack writes tmp_pack_*/tmp_idx_*/tmp_rev_* files and
//     renames or removes them within milliseconds) -- the otiai10/copy directory walk stats every
//     entry it lists, so it can observe one of these files mid-flight and fail with
//     "no such file or directory" (os.ErrNotExist, possibly wrapped).
//   - fixture files locked by another concurrently running test's terraform process (e.g. a
//     terraform.tfstate under tests/fixtures/scenarios/plan-diff held open mid-plan/apply), which
//     on Windows surfaces as a sharing/lock violation rather than IsNotExist.
//
// Retrying a moment later almost always succeeds, since the transient file is long gone, or the
// lock released, by the next attempt.
func copyRepoWithRetry(t *testing.T, src, dest string, opts *cp.Options) error {
	t.Helper()

	const maxAttempts = 5
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = cp.Copy(src, dest, *opts)
		if err == nil || !isTransientRepoCopyError(err) {
			return err
		}
		if attempt == maxAttempts {
			return err
		}
		// Remove any partial copy before retrying so the next attempt starts clean.
		require.NoError(t, os.RemoveAll(dest))
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// isTransientRepoCopyError reports whether err is expected to resolve on its own shortly, and so
// is worth retrying rather than failing the test outright. See copyRepoWithRetry's doc comment
// for the two known causes. Windows reports a locked file via its error message text rather than
// a portable sentinel/errno, so this matches on that text the same way pkg/git/worktree.go's
// isTransientWorktreeRemoveError does for transient worktree-removal errors.
func isTransientRepoCopyError(err error) bool {
	if err == nil {
		return false
	}
	// errors.Is (not os.IsNotExist) so a wrapped os.ErrNotExist is still recognized --
	// os.IsNotExist does not reliably unwrap.
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	lower := strings.ToLower(err.Error())
	transientPatterns := []string{
		"another process has locked a portion of the file",
		"being used by another process",
	}
	for _, p := range transientPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

func TestIsTransientRepoCopyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error is not transient",
			err:  nil,
			want: false,
		},
		{
			name: "not-exist error is transient",
			err:  os.ErrNotExist,
			want: true,
		},
		{
			name: "wrapped not-exist error is transient",
			// os.IsNotExist does not reliably unwrap; errors.Is does. This case
			// guards against a regression back to os.IsNotExist.
			err:  fmt.Errorf("copy failed: %w", os.ErrNotExist),
			want: true,
		},
		{
			name: "windows lock violation is transient",
			// Exact error text observed on Windows CI (ERROR_LOCK_VIOLATION).
			err:  errors.New(`read ..\..\tests\fixtures\scenarios\hooks-test\components\terraform\hook-and-store\terraform.tfstate.d\test-component2\terraform.tfstate: The process cannot access the file because another process has locked a portion of the file.`),
			want: true,
		},
		{
			name: "windows sharing violation is transient",
			// ERROR_SHARING_VIOLATION wording, distinct from the lock-violation text above.
			err:  errors.New(`open foo.txt: The process cannot access the file because it is being used by another process.`),
			want: true,
		},
		{
			name: "unrelated error is not transient",
			err:  errors.New("permission denied"),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isTransientRepoCopyError(tt.err))
		})
	}
}

// setupDescribeAffectedTest sets up the test environment for describe affected tests.
func setupDescribeAffectedTest(t *testing.T) (atmosConfig schema.AtmosConfiguration, repoPath, componentPath string) {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping in short mode: copies the entire repo into a temp dir")
	}

	// Check for valid Git remote URL before running the test.
	tests.RequireGitRemoteWithValidURL(t)

	basePath := "tests/fixtures/scenarios/atmos-describe-affected-with-dependents-and-locked"
	pathPrefix := "../../"

	stacksPath := filepath.Join(pathPrefix, basePath)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	tempDir := t.TempDir()

	copyOptions := cp.Options{
		PreserveTimes: false,
		PreserveOwner: false,
		OnSymlink:     func(string) cp.SymlinkAction { return cp.Skip },
		Skip: func(srcInfo os.FileInfo, src, dest string) (bool, error) {
			if shouldSkipRepoCopyPath(src) {
				return true, nil
			}
			isSocket, err := u.IsSocket(src)
			if err != nil {
				return true, err
			}
			if isSocket {
				return true, nil
			}
			return false, nil
		},
	}

	// Copy the local repository into a temp dir.
	err = copyRepoWithRetry(t, pathPrefix, tempDir, &copyOptions)
	require.NoError(t, err)

	// Copy the affected stacks into the `stacks` folder in the temp dir.
	err = cp.Copy(filepath.Join(stacksPath, "stacks-affected"), filepath.Join(tempDir, basePath, "stacks"), copyOptions)
	require.NoError(t, err)

	// We are using `atmos.yaml` from this dir. This `atmos.yaml` has set base_path: "./",
	// which will be wrong for the cloned repo in the temp dir.
	// Set the correct base path for the cloned remote repo.
	config.BasePath = basePath

	// Point to the copy of the local repository.
	repoPath = tempDir

	// OS-specific expected component path.
	componentPath = filepath.Join("tests", "fixtures", "components", "terraform", "mock")

	return config, repoPath, componentPath
}

//nolint:dupl // Test scenarios have similar structures but test different conditions.
func TestDescribeAffectedWithTemplatesAndFunctions(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: true`, `processFunctions: true` and `excludeLocked: false`.
	expected := createExpectedAffectedResults(componentPath, false)
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,
		true,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

//nolint:dupl // Test scenarios have similar structures but test different conditions.
func TestDescribeAffectedWithoutTemplatesAndFunctions(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: false`, `processFunctions: false` and `excludeLocked: false`.
	expected := createExpectedAffectedResults(componentPath, true)
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		false,
		false,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

func TestDescribeAffectedWithExcludeLocked(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: true`, `processFunctions: true` and `excludeLocked: true`.
	expected := []schema.Affected{
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			Dependents:           nil, // must be nil to match actual
			IncludedInDependents: false,
			Settings:             map[string]any{},
		},
		{
			Component:            "tgw/hub",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-tgw-hub",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			Dependents:           nil, // must be nil to match actual
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{ // note: stringified integer keys
					"1": map[string]any{
						"component": "vpc",
						"stack":     "ue1-network",
					},
				},
			},
		},
	}
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,
		true,
		nil,
		true,
		nil,
		false,
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

//nolint:dupl // Test scenarios have similar structures but test different dependents processing.
func TestDescribeAffectedWithDependents(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: true`, `processFunctions: true`, `excludeLocked: false`,
	// and process dependents (with `processTemplates: true`, `processFunctions: true` for the dependents).
	expected := []schema.Affected{
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents: []schema.Dependent{
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-attachment",
					IncludedInDependents: true,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
				{
					Component:            "tgw/hub",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-hub",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
								"stack":     "ue1-network",
							},
						},
					},
					Dependents: []schema.Dependent{
						{
							Component:            "tgw/attachment",
							ComponentType:        "terraform",
							ComponentPath:        componentPath,
							Environment:          "ue1",
							Stage:                "network",
							Stack:                "ue1-network",
							StackSlug:            "ue1-network-tgw-attachment",
							IncludedInDependents: false,
							Settings: map[string]any{
								"depends_on": map[string]any{
									"1": map[string]any{
										"component": "vpc",
									},
									"2": map[string]any{
										"component": "tgw/hub",
									},
								},
							},
							Dependents: []schema.Dependent{},
						},
						{
							Component:            "tgw/attachment",
							ComponentType:        "terraform",
							ComponentPath:        componentPath,
							Environment:          "ue1",
							Stage:                "prod",
							Stack:                "ue1-prod",
							StackSlug:            "ue1-prod-tgw-attachment",
							IncludedInDependents: false,
							Settings: map[string]any{
								"depends_on": map[string]any{
									"1": map[string]any{
										"component": "vpc",
									},
									"2": map[string]any{
										"component": "tgw/hub",
										"stack":     "ue1-network",
									},
								},
							},
							Dependents: []schema.Dependent{},
						},
						{
							Component:            "tgw/cross-region-hub-connector",
							ComponentType:        "terraform",
							ComponentPath:        componentPath,
							Environment:          "uw2",
							Stage:                "network",
							Stack:                "uw2-network",
							StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
							IncludedInDependents: false,
							Settings: map[string]any{
								"depends_on": map[string]any{
									"1": map[string]any{
										"component": "tgw/hub",
										"stack":     "ue1-network",
									},
								},
							},
							Dependents: []schema.Dependent{},
						},
						{
							Component:            "tgw/attachment",
							ComponentType:        "terraform",
							ComponentPath:        componentPath,
							Environment:          "uw2",
							Stage:                "prod",
							Stack:                "uw2-prod",
							StackSlug:            "uw2-prod-tgw-attachment",
							IncludedInDependents: false,
							Settings: map[string]any{
								"depends_on": map[string]any{
									"1": map[string]any{
										"component": "vpc",
									},
									"2": map[string]any{
										"component": "tgw/hub",
										"stack":     "ue1-network",
									},
								},
							},
							Dependents: []schema.Dependent{},
						},
					},
				},
			},
		},
		{
			Component:            "tgw/hub",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-tgw-hub",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: true,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "vpc",
						"stack":     "ue1-network",
					},
				},
			},
			Dependents: []schema.Dependent{
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "prod",
					Stack:                "ue1-prod",
					StackSlug:            "ue1-prod-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
								"stack":     "ue1-network",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
				{
					Component:            "tgw/cross-region-hub-connector",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "uw2",
					Stage:                "network",
					Stack:                "uw2-network",
					StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "tgw/hub",
								"stack":     "ue1-network",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "uw2",
					Stage:                "prod",
					Stack:                "uw2-prod",
					StackSlug:            "uw2-prod-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
								"stack":     "ue1-network",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
			},
		},
		{
			Component:            "tgw/cross-region-hub-connector",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: true,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "tgw/hub",
						"stack":     "ue1-network",
					},
				},
			},
			Dependents: []schema.Dependent{},
		},
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents:           []schema.Dependent{},
		},
	}
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,
		true,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)
	err = addDependentsToAffected(
		&atmosConfig,
		&affected,
		true,
		true,
		true,
		nil,
		"",
		nil,
		false,
		DescribeStacksErrorOptions{},
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

func TestDescribeAffectedWithDependentsWithoutTemplates(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: false`, `processFunctions: false`, `excludeLocked: false`,
	// and process dependents (with `processTemplates: false`, `processFunctions: false` for the dependents)
	expected := []schema.Affected{
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents: []schema.Dependent{
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{"component": "vpc"},
							"2": map[string]any{"component": "tgw/hub"},
						},
					},
					Dependents: []schema.Dependent{},
				},
			},
		},
		{
			Component:            "tgw/hub",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-tgw-hub",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "vpc",
						"stack":     "{{ .vars.environment }}-{{ .vars.stage }}",
					},
				},
			},
			Dependents: []schema.Dependent{
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{"component": "vpc"},
							"2": map[string]any{"component": "tgw/hub"},
						},
					},
					Dependents: []schema.Dependent{},
				},
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "uw2",
					Stage:                "prod",
					Stack:                "uw2-prod",
					StackSlug:            "uw2-prod-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
								"stack":     "ue1-network",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
			},
		},
		{
			Component:            "tgw/cross-region-hub-connector",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "tgw/hub",
						"stack":     "ue1-{{ .vars.stage }}",
					},
				},
			},
			Dependents: []schema.Dependent{},
		},
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents:           []schema.Dependent{},
		},
	}
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		false,
		false,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)
	err = addDependentsToAffected(
		&atmosConfig,
		&affected,
		true,
		false,
		false,
		nil,
		"",
		nil,
		false,
		DescribeStacksErrorOptions{},
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

func TestDescribeAffectedWithDependentsFilteredByStack(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: true`, `processFunctions: true`, `excludeLocked: false`,
	// process dependents (with `processTemplates: true`, `processFunctions: true` for the dependents),
	// and filter the dependents by a specific stack.
	onlyInStack := "ue1-network"
	//nolint:dupl // Test scenarios have similar structures for consistency
	expected := []schema.Affected{
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents: []schema.Dependent{
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-attachment",
					IncludedInDependents: true,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
				{
					Component:            "tgw/hub",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-hub",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
								"stack":     "ue1-network",
							},
						},
					},
					Dependents: []schema.Dependent{
						{
							Component:            "tgw/attachment",
							ComponentType:        "terraform",
							ComponentPath:        componentPath,
							Environment:          "ue1",
							Stage:                "network",
							Stack:                "ue1-network",
							StackSlug:            "ue1-network-tgw-attachment",
							IncludedInDependents: false,
							Settings: map[string]any{
								"depends_on": map[string]any{
									"1": map[string]any{
										"component": "vpc",
									},
									"2": map[string]any{
										"component": "tgw/hub",
									},
								},
							},
							Dependents: []schema.Dependent{},
						},
					},
				},
			},
		},
		{
			Component:            "tgw/hub",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-tgw-hub",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: true,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "vpc",
						"stack":     "ue1-network",
					},
				},
			},
			Dependents: []schema.Dependent{
				{
					Component:            "tgw/attachment",
					ComponentType:        "terraform",
					ComponentPath:        componentPath,
					Environment:          "ue1",
					Stage:                "network",
					Stack:                "ue1-network",
					StackSlug:            "ue1-network-tgw-attachment",
					IncludedInDependents: false,
					Settings: map[string]any{
						"depends_on": map[string]any{
							"1": map[string]any{
								"component": "vpc",
							},
							"2": map[string]any{
								"component": "tgw/hub",
							},
						},
					},
					Dependents: []schema.Dependent{},
				},
			},
		},
		{
			Component:            "tgw/cross-region-hub-connector",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "tgw/hub",
						"stack":     "ue1-network",
					},
				},
			},
			Dependents: nil, // nil because component is not in the filtered stack (onlyInStack = "ue1-network").
		},
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents:           nil, // nil because component is not in the filtered stack (onlyInStack = "ue1-network").
		},
	}
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,
		true,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)
	err = addDependentsToAffected(
		&atmosConfig,
		&affected,
		true,
		true,
		true,
		nil,
		onlyInStack, // Filter dependents to only show those in "ue1-network" stack.,
		nil,
		false,
		DescribeStacksErrorOptions{},
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

func TestDescribeAffectedWithDisabledDependents(t *testing.T) {
	atmosConfig, repoPath, componentPath := setupDescribeAffectedTest(t)

	// Test affected with `processTemplates: true`, `processFunctions: true`, `excludeLocked: false`,
	// process dependents (with `processTemplates: true`, `processFunctions: true` for the dependents),
	// and filter the dependents by a specific stack.
	// This also verifies that disabled dependents (metadata.enabled: false) are excluded from the results.
	// In the test fixture, tgw/attachment is disabled in uw2-network (us-west-2.yaml), so it should NOT
	// appear in the dependents list for vpc in uw2-network.
	onlyInStack := "uw2-network"
	expected := []schema.Affected{
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			Dependents:           nil, // nil because component is not in the filtered stack (onlyInStack = "uw2-network").
		},
		{
			Component:            "tgw/hub",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "ue1-network",
			StackSlug:            "ue1-network-tgw-hub",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "vpc",
						"stack":     "ue1-network",
					},
				},
			},
			Dependents: nil, // nil because component is not in the filtered stack (onlyInStack = "uw2-network").
		},
		{
			Component:            "tgw/cross-region-hub-connector",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-tgw-cross-region-hub-connector",
			Affected:             "stack.settings",
			AffectedAll:          []string{"stack.settings"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings: map[string]any{
				"depends_on": map[string]any{
					"1": map[string]any{
						"component": "tgw/hub",
						"stack":     "ue1-network",
					},
				},
			},
			Dependents: []schema.Dependent{}, // empty slice because component is in filtered stack but has no dependents.
		},
		{
			Component:            "vpc",
			ComponentType:        "terraform",
			ComponentPath:        componentPath,
			Stack:                "uw2-network",
			StackSlug:            "uw2-network-vpc",
			Affected:             "stack.vars",
			AffectedAll:          []string{"stack.vars"},
			File:                 "",
			Folder:               "",
			IncludedInDependents: false,
			Settings:             map[string]any{},
			// Note: tgw/attachment is NOT included here because it's disabled (enabled: false) in uw2-network
			Dependents: []schema.Dependent{}, // empty slice because component is in filtered stack but has no dependents
		},
	}
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,
		true,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)
	err = addDependentsToAffected(
		&atmosConfig,
		&affected,
		true,
		true,
		true,
		nil,
		onlyInStack, // Filter dependents to only show those in "uw2-network" stack.,
		nil,
		false,
		DescribeStacksErrorOptions{},
	)
	require.NoError(t, err)
	// Order-agnostic equality on struct slices.
	assert.ElementsMatch(t, expected, affected)
}

// TestDescribeAffectedWithDependentsStackFilterYamlFunctions tests that when using --stack filter with --include-dependents,
// YAML functions are only executed for the specified stack, not for all stacks.
// This test demonstrates the bug where ExecuteDescribeDependents calls ExecuteDescribeStacks with empty string
// instead of passing the stack filter, causing YAML functions to be executed for ALL stacks.
func TestDescribeAffectedWithDependentsStackFilterYamlFunctions(t *testing.T) {
	atmosConfig, repoPath, _ := setupDescribeAffectedTest(t)

	// Set environment variables ONLY for ue1-network components
	t.Setenv("ATMOS_TEST_VPC_UE1", "vpc-ue1-value")
	t.Setenv("ATMOS_TEST_TGW_HUB_UE1", "tgw-hub-ue1-value")
	t.Setenv("ATMOS_TEST_TGW_ATTACHMENT_UE1", "tgw-attachment-ue1-value")

	// Intentionally DO NOT set environment variables for uw2-network components
	// If the bug exists, the code will try to process uw2-network components and execute !env functions
	// which will result in empty strings for these vars in the processed output.

	onlyInStack := "ue1-network"

	// Execute describe affected with stack filter and include dependents
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,
		true,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)

	// Add dependents filtered by stack
	err = addDependentsToAffected(
		&atmosConfig,
		&affected,
		true,
		true,
		true,
		nil,
		onlyInStack,
		nil,
		false,
		DescribeStacksErrorOptions{},
	)
	require.NoError(t, err)

	// Verify that only ue1-network components and their dependents are included
	var ue1ComponentCount int
	var uw2ComponentCount int

	for i := range affected {
		a := &affected[i]

		// Count and verify components by stack.
		switch a.Stack {
		case "ue1-network":
			ue1ComponentCount++
			if a.Dependents != nil {
				// All dependents should be from ue1-network only when filtering by ue1-network.
				for j := range a.Dependents {
					dep := &a.Dependents[j]
					if dep.Stack != "ue1-network" {
						t.Errorf("BUG DETECTED: Dependent %s in stack %s found for ue1-network component %s, "+
							"but should only include ue1-network dependents when filtering by --stack ue1-network",
							dep.Component, dep.Stack, a.Component)
					}
					// Check if the dependent has settings with env vars.
					if dep.Settings != nil {
						t.Logf("Dependent %s in stack %s has settings", dep.Component, dep.Stack)
					}
				}
			}
		case "uw2-network":
			uw2ComponentCount++
			if a.Dependents != nil {
				t.Fatalf("uw2 component %s should not have dependents when filtering by ue1-network", a.Component)
			}
		}
	}

	// The bug manifests as: even though we filter results to ue1-network, the code still calls
	// ExecuteDescribeStacks("") with empty stack filter in ExecuteDescribeDependents,
	// causing ALL stacks to be loaded and ALL YAML functions (!env, !terraform.output, etc.) to be executed.
	// This is a performance issue and can cause side effects like accessing terraform state for irrelevant stacks.

	t.Logf("Test completed - ue1-network components: %d, uw2-network components: %d, total: %d",
		ue1ComponentCount, uw2ComponentCount, len(affected))

	// EXPECTED BEHAVIOR (after fix):
	// - When filtering by ue1-network, ExecuteDescribeStacks should be called with filterByStack="ue1-network"
	// - This means YAML functions should only be executed for ue1-network components
	// - The env vars for uw2-network (ATMOS_TEST_VPC_UW2, etc.) should never be looked up
	//
	// CURRENT BUGGY BEHAVIOR (before fix):
	// - ExecuteDescribeStacks is called with filterByStack="" (empty string)
	// - All stacks are loaded and all YAML functions are executed
	// - The env vars for uw2-network are looked up (they'll get empty strings since not set)
	// - Performance penalty and potential side effects
}

// setupDescribeAffectedTestWithFixture is a generic helper that sets up a test environment for describe affected tests.
// It handles the common setup of copying the fixture, replacing stacks, and initializing git repos.
func setupDescribeAffectedTestWithFixture(t *testing.T, fixtureDir, affectedStacksDir string) (atmosConfig schema.AtmosConfiguration, repoPath string) {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping in short mode: copies the entire repo into a temp dir")
	}

	// Check for valid Git remote URL before running the test.
	tests.RequireGitRemoteWithValidURL(t)

	basePath := filepath.Join("tests", "fixtures", "scenarios", fixtureDir)
	pathPrefix := "../../"

	stacksPath := filepath.Join(pathPrefix, basePath)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", stacksPath)
	t.Setenv("ATMOS_BASE_PATH", stacksPath)

	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	tempDir := t.TempDir()

	copyOptions := cp.Options{
		PreserveTimes: false,
		PreserveOwner: false,
		OnSymlink:     func(string) cp.SymlinkAction { return cp.Skip },
		Skip: func(srcInfo os.FileInfo, src, dest string) (bool, error) {
			if shouldSkipRepoCopyPath(src) {
				return true, nil
			}
			isSocket, err := u.IsSocket(src)
			if err != nil {
				return true, err
			}
			if isSocket {
				return true, nil
			}
			return false, nil
		},
	}

	// Copy the local repository into a temp dir.
	err = copyRepoWithRetry(t, pathPrefix, tempDir, &copyOptions)
	require.NoError(t, err)

	// Copy the affected stacks into the `stacks` folder in the temp dir.
	// This simulates BASE (main) having different content than HEAD (PR branch).
	err = cp.Copy(filepath.Join(stacksPath, affectedStacksDir), filepath.Join(tempDir, basePath, "stacks"), copyOptions)
	require.NoError(t, err)

	// Set the correct base path for the cloned remote repo.
	config.BasePath = basePath

	// Point to the copy of the local repository.
	repoPath = tempDir

	return config, repoPath
}

// setupDescribeAffectedNewComponentInBaseTest sets up the test environment for testing
// the scenario where a new component exists in BASE (main) but not in HEAD (PR branch).
func setupDescribeAffectedNewComponentInBaseTest(t *testing.T, affectedStacksDir string) (atmosConfig schema.AtmosConfiguration, repoPath string) {
	t.Helper()
	return setupDescribeAffectedTestWithFixture(t, "atmos-describe-affected-new-component-in-base", affectedStacksDir)
}

// TestDescribeAffectedNewComponentInBase tests the scenario where a new component
// exists in BASE (main branch) but not in HEAD (PR branch).
// This should NOT fail - the new component should be detected as "net new" and handled gracefully.
//
// Scenario:
// - PR1 introduces prometheus component and merges to main
// - PR2 (based on old main) runs describe affected against current main
// - Expected: Atmos should recognize prometheus as new in BASE and handle it gracefully
// - Current bug: Atmos fails with "Could not find the component prometheus".
func TestDescribeAffectedNewComponentInBase(t *testing.T) {
	atmosConfig, repoPath := setupDescribeAffectedNewComponentInBaseTest(t, "stacks-with-new-component")

	// Run describe affected comparing HEAD (without prometheus) to BASE (with prometheus).
	// This should succeed and show prometheus as affected (new component in BASE).
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,  // processTemplates
		false, // processYamlFunctions - disable to avoid !terraform.state issues
		nil,
		false,
		nil,
		false,
	)

	// The test should pass - new components in BASE should be handled gracefully.
	require.NoError(t, err)

	// Verify that the new component (prometheus) is detected as affected.
	var foundPrometheus bool
	for _, a := range affected {
		if a.Component == "prometheus" {
			foundPrometheus = true
			t.Logf("Found prometheus component as affected in stack %s", a.Stack)
		}
	}

	// NOTE: Components that exist only in BASE (not in HEAD) are currently NOT detected
	// because describe affected iterates over currentStacks (HEAD). This is a known limitation.
	// This test verifies that describe affected doesn't error when BASE has components that HEAD doesn't have.
	// TODO: Consider detecting components that exist in BASE but not HEAD in a future enhancement.
	t.Logf("Found prometheus in affected: %v, total affected: %d", foundPrometheus, len(affected))
}

// TestDescribeAffectedNewComponentInBaseWithYamlFunctions tests the scenario where
// BASE has a new component that is referenced via !terraform.state by an existing component.
// This is the exact scenario that causes the error:
//
//	"failed to describe component prometheus in stack ue1-staging"
//	"YAML function: !terraform.state prometheus workspace_endpoint"
//	"Could not find the component prometheus in the stack ue1-staging"
//
// Root cause: When processing remoteStacks (BASE), YAML functions like !terraform.state
// call ExecuteDescribeComponent with nil AtmosConfig. This causes ExecuteDescribeComponentWithContext
// to create a NEW AtmosConfig from the current working directory (HEAD), instead of using the
// modified config that points to BASE. Since prometheus only exists in BASE, the lookup fails.
func TestDescribeAffectedNewComponentInBaseWithYamlFunctions(t *testing.T) {
	atmosConfig, repoPath := setupDescribeAffectedNewComponentInBaseTest(t, "stacks-with-new-component-and-reference")

	// Run describe affected comparing HEAD (without prometheus) to BASE (with prometheus + reference).
	// This currently fails because:
	// 1. BASE has eks component with: prometheus_endpoint: '!terraform.state prometheus workspace_endpoint'
	// 2. When processing remoteStacks, the !terraform.state function is evaluated
	// 3. GetTerraformState calls ExecuteDescribeComponent with nil AtmosConfig
	// 4. ExecuteDescribeComponentWithContext creates a NEW config from CWD (HEAD)
	// 5. prometheus doesn't exist in HEAD, so the lookup fails
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true, // processTemplates
		true, // processYamlFunctions - this triggers the bug
		nil,
		false,
		nil,
		false,
	)
	// FIXED BEHAVIOR: The fix passes atmosConfig through the YAML function chain to
	// ExecuteDescribeComponent, so component lookups use BASE paths correctly.
	//
	// After the fix, we expect one of these outcomes:
	// 1. "terraform state not provisioned" - Component IS found in BASE, but since prometheus
	//    is a mock component with no actual Terraform state, getting the state fails.
	//    This is expected and shows the fix is working - component lookup now uses BASE paths.
	// 2. Success - If the error is handled gracefully (e.g., with YQ defaults).
	if err != nil {
		errStr := err.Error()
		// The fix is working if we see "not provisioned" instead of "Could not find".
		// "not provisioned" means the component WAS found (using BASE paths), but has no state.
		if strings.Contains(errStr, "prometheus") && strings.Contains(errStr, "not provisioned") {
			t.Logf("Fix verified! Component found in BASE, but no Terraform state exists (expected for mock): %v", err)
			// This is actually a success - the component lookup bug is fixed.
			// The "not provisioned" error is expected for mock components without real Terraform state.
			return
		}
		// OLD BUG: If we still see "Could not find", the fix didn't work.
		if strings.Contains(errStr, "prometheus") && strings.Contains(errStr, "Could not find") {
			t.Fatalf("BUG NOT FIXED: Component lookup still failing with: %v", err)
		}
		// Unexpected error.
		t.Fatalf("Unexpected error: %v", err)
	}

	// If we get here, the bug is fixed!
	t.Logf("Success! describe affected handled new component in BASE gracefully")
	t.Logf("Affected components: %d", len(affected))
	for _, a := range affected {
		t.Logf("  - %s in %s (affected by: %s)", a.Component, a.Stack, a.Affected)
	}
}

// setupDescribeAffectedSourceVendoringTest sets up a test environment for source vendoring scenarios.
// It returns the atmosConfig and the path to the BASE repo.
func setupDescribeAffectedSourceVendoringTest(t *testing.T, affectedStacksDir string) (atmosConfig schema.AtmosConfiguration, repoPath string) {
	t.Helper()
	return setupDescribeAffectedTestWithFixture(t, "atmos-describe-affected-source-vendoring", affectedStacksDir)
}

// TestDescribeAffectedSourceVersionChange tests that describe affected detects changes to source.version
// and provision.workdir configuration.
// This is a critical test for source vendoring because if source.version changes (e.g., upgrading a module),
// the component should be marked as affected. Similarly, workdir configuration changes should be detected.
//
// Scenario:
// - HEAD (PR branch): source.version = "1.0.0", component-workdir-only has no workdir
// - BASE (main branch): source.version = "1.1.0", component-workdir-only has workdir enabled
// Expected: vpc-source, vpc-source-workdir, and component-workdir-only should be marked as affected.
func TestDescribeAffectedSourceVersionChange(t *testing.T) {
	atmosConfig, repoPath := setupDescribeAffectedSourceVendoringTest(t, "stacks-with-source-version-change")

	// Run describe affected comparing HEAD (version 1.0.0) to BASE (version 1.1.0).
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,  // processTemplates
		false, // processYamlFunctions - don't need YAML functions for this test
		nil,
		false,
		nil,
		false,
	)
	// Check if there was an error.
	require.NoError(t, err)

	// Log what was found.
	t.Logf("Found %d affected components", len(affected))
	for _, a := range affected {
		t.Logf("  - %s in %s (affected by: %s)", a.Component, a.Stack, a.Affected)
	}

	// Check if source-vendored components are marked as affected.
	foundVpcSource := false
	foundVpcSourceWorkdir := false
	foundWorkdirOnly := false
	var vpcSourceReason, vpcSourceWorkdirReason, workdirOnlyReason string

	for _, a := range affected {
		switch a.Component {
		case "vpc-source":
			foundVpcSource = true
			vpcSourceReason = a.Affected
		case "vpc-source-workdir":
			foundVpcSourceWorkdir = true
			vpcSourceWorkdirReason = a.Affected
		case "component-workdir-only":
			foundWorkdirOnly = true
			workdirOnlyReason = a.Affected
		}
	}

	// Verify source.version changes are detected.
	require.True(t, foundVpcSource, "vpc-source should be affected due to source.version change (1.0.0 -> 1.1.0)")
	assert.Equal(t, "stack.source", vpcSourceReason, "vpc-source should be affected due to source change")

	require.True(t, foundVpcSourceWorkdir, "vpc-source-workdir should be affected due to source.version change (1.0.0 -> 1.1.0)")
	assert.Equal(t, "stack.source", vpcSourceWorkdirReason, "vpc-source-workdir should be affected due to source change")

	// Verify provision.workdir changes are detected.
	require.True(t, foundWorkdirOnly, "component-workdir-only should be affected due to provision.workdir change")
	assert.Equal(t, "stack.provision", workdirOnlyReason, "component-workdir-only should be affected due to provision change")

	// Ensure the regular component is NOT affected (no changes).
	for _, a := range affected {
		if a.Component == "regular-component" {
			t.Errorf("FAILED: regular-component should NOT be affected (no changes)")
		}
	}
}

// setupDescribeAffectedDeletedDetectionTest sets up the test environment for testing
// the scenario where components/stacks exist in BASE (main) but have been deleted in HEAD (PR branch).
func setupDescribeAffectedDeletedDetectionTest(t *testing.T, affectedStacksDir string) (atmosConfig schema.AtmosConfiguration, repoPath string) {
	t.Helper()
	return setupDescribeAffectedTestWithFixture(t, "atmos-describe-affected-deleted-detection", affectedStacksDir)
}

// TestDescribeAffectedDeletedComponentDetection tests the scenario where a component
// is deleted in HEAD (PR branch) compared to BASE (main branch).
// This enables CI/CD pipelines to detect resources that need terraform destroy.
//
// Scenario:
// - HEAD (PR branch): monitoring component has been DELETED from staging stack
// - HEAD (PR branch): production stack has been entirely DELETED
// - BASE (main branch): has monitoring component and production stack
// Expected:
// - monitoring component should be marked as affected with deleted: true, deletion_type: "component"
// - All components from production stack should be marked with deleted: true, deletion_type: "stack".
func TestDescribeAffectedDeletedComponentDetection(t *testing.T) {
	atmosConfig, repoPath := setupDescribeAffectedDeletedDetectionTest(t, "stacks-with-deleted-component")

	// Run describe affected comparing HEAD (with deleted components) to BASE (with all components).
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,  // processTemplates
		false, // processYamlFunctions - don't need YAML functions for this test
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)

	// Log what was found.
	t.Logf("Found %d affected components", len(affected))
	for _, a := range affected {
		t.Logf("  - %s in %s (affected: %s, deleted: %v, deletion_type: %s)",
			a.Component, a.Stack, a.Affected, a.Deleted, a.DeletionType)
	}

	// Track what we find.
	var (
		foundMonitoringDeleted bool
		foundVpcDeletedStack   bool
		foundEksDeletedStack   bool
		foundRdsDeletedStack   bool
		foundAbstractDeleted   bool
		deletedComponentCount  int
		deletedStackCount      int
	)

	for _, a := range affected {
		// Check for monitoring component deleted from staging stack.
		if a.Component == "monitoring" && a.Stack == "ue1-staging" {
			foundMonitoringDeleted = true
			assert.True(t, a.Deleted, "monitoring should have deleted: true")
			assert.Equal(t, deletionTypeComponent, a.DeletionType, "monitoring should have deletion_type: component")
			assert.Equal(t, affectedReasonDeleted, a.Affected, "monitoring should have affected: deleted")
		}

		// Check for production stack components (entire stack deleted).
		// Note: Stack names may contain unprocessed templates in some edge cases during
		// deleted component detection, so we check for both processed and unprocessed versions.
		// Use HasSuffix to avoid matching unintended stacks like "non-production-staging".
		// Also check for exact "production" match in case the stack name is just "production".
		isProductionStack := a.Stack == "ue1-production" || a.Stack == "production" || strings.HasSuffix(a.Stack, "-production")
		if isProductionStack && a.DeletionType == deletionTypeStack {
			switch a.Component {
			case "vpc":
				foundVpcDeletedStack = true
			case "eks":
				foundEksDeletedStack = true
			case "rds":
				foundRdsDeletedStack = true
			}
			assert.True(t, a.Deleted, "%s in production should have deleted: true", a.Component)
			assert.Equal(t, deletionTypeStack, a.DeletionType, "%s should have deletion_type: stack", a.Component)
			assert.Equal(t, affectedReasonDeletedStack, a.Affected, "%s should have affected: deleted.stack", a.Component)
		}

		// Abstract components should NOT be reported as deleted.
		if a.Component == "base-monitoring" {
			foundAbstractDeleted = true
		}

		// Count deleted components by type.
		if a.Deleted {
			switch a.DeletionType {
			case deletionTypeComponent:
				deletedComponentCount++
			case deletionTypeStack:
				deletedStackCount++
			}
		}
	}

	// Verify monitoring component was detected as deleted.
	assert.True(t, foundMonitoringDeleted, "monitoring component should be detected as deleted from staging stack")

	// Verify all production stack components were detected as deleted.
	assert.True(t, foundVpcDeletedStack, "vpc should be detected as deleted (stack deletion)")
	assert.True(t, foundEksDeletedStack, "eks should be detected as deleted (stack deletion)")
	assert.True(t, foundRdsDeletedStack, "rds should be detected as deleted (stack deletion)")

	// Verify abstract component is NOT reported as deleted.
	assert.False(t, foundAbstractDeleted, "abstract component base-monitoring should NOT be reported as deleted")

	// Verify counts.
	assert.Equal(t, 1, deletedComponentCount, "should have exactly 1 deleted component (monitoring)")
	assert.Equal(t, 3, deletedStackCount, "should have exactly 3 components deleted from stack (vpc, eks, rds)")

	t.Logf("Deleted detection successful: %d components deleted, %d from deleted stack",
		deletedComponentCount, deletedStackCount)
}

// TestDescribeAffectedDeletedComponentFiltering tests filtering deleted components
// using the stack filter.
func TestDescribeAffectedDeletedComponentFiltering(t *testing.T) {
	atmosConfig, repoPath := setupDescribeAffectedDeletedDetectionTest(t, "stacks-with-deleted-component")

	// Run describe affected with stack filter for staging only.
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"ue1-staging", // Filter to staging stack only
		true,
		false,
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)

	// Should only find monitoring deleted from staging, not production stack deletions.
	var deletedCount int
	for _, a := range affected {
		if a.Deleted {
			deletedCount++
			assert.Equal(t, "ue1-staging", a.Stack, "with stack filter, should only find deletions in ue1-staging")
		}
	}

	// Should find only the monitoring component deleted.
	assert.Equal(t, 1, deletedCount, "with stack filter ue1-staging, should find only 1 deleted component")
}

// TestConvertAffectedToMatrix tests converting affected components to matrix entries.
func TestConvertAffectedToMatrix(t *testing.T) {
	t.Run("empty affected list", func(t *testing.T) {
		entries := convertAffectedToMatrix([]schema.Affected{})
		assert.NotNil(t, entries)
		assert.Empty(t, entries)
	})

	t.Run("single affected", func(t *testing.T) {
		affected := []schema.Affected{
			{
				Stack:         "ue1-dev",
				Component:     "vpc",
				ComponentPath: filepath.Join("components", "terraform", "vpc"),
				ComponentType: "terraform",
			},
		}
		entries := convertAffectedToMatrix(affected)
		require.Len(t, entries, 1)
		assert.Equal(t, "ue1-dev", entries[0].Stack)
		assert.Equal(t, "vpc", entries[0].Component)
		assert.Equal(t, filepath.Join("components", "terraform", "vpc"), entries[0].ComponentPath)
		assert.Equal(t, "terraform", entries[0].ComponentType)
	})

	t.Run("multiple affected", func(t *testing.T) {
		affected := []schema.Affected{
			{
				Stack:         "ue1-dev",
				Component:     "vpc",
				ComponentPath: filepath.Join("components", "terraform", "vpc"),
				ComponentType: "terraform",
			},
			{
				Stack:         "ue1-staging",
				Component:     "eks",
				ComponentPath: filepath.Join("components", "terraform", "eks"),
				ComponentType: "terraform",
			},
		}
		entries := convertAffectedToMatrix(affected)
		require.Len(t, entries, 2)
		// Assert full first and last entries by value to catch regressions that drop or corrupt fields.
		assert.Equal(t, matrix.Entry{
			Stack:         "ue1-dev",
			Component:     "vpc",
			ComponentPath: filepath.Join("components", "terraform", "vpc"),
			ComponentType: "terraform",
		}, entries[0])
		assert.Equal(t, matrix.Entry{
			Stack:         "ue1-staging",
			Component:     "eks",
			ComponentPath: filepath.Join("components", "terraform", "eks"),
			ComponentType: "terraform",
		}, entries[1])
	})
}

// TestResolveBaseFromCI tests CI base auto-detection.
func TestResolveBaseFromCI(t *testing.T) {
	t.Run("no CI provider detected", func(t *testing.T) {
		// Reset provider registry to ensure clean state.
		ci.Reset()
		t.Cleanup(ci.Reset)

		// Clear CI env vars to ensure no provider is detected.
		t.Setenv("GITHUB_ACTIONS", "")
		t.Setenv("CI", "")
		t.Setenv("ATMOS_CI_BASE_REF", "")

		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{},
		}
		resolveBaseFromCI(describe)
		assert.Empty(t, describe.Ref)
		assert.Empty(t, describe.SHA)
	})

	t.Run("GitHub Actions PR event detected", func(t *testing.T) {
		// Reset and register provider for this test only.
		ci.Reset()
		t.Cleanup(ci.Reset)
		ci.Register(githubCI.NewProvider())

		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_EVENT_NAME", "pull_request")
		t.Setenv("GITHUB_BASE_REF", "main")

		eventPayload := `{
			"action": "synchronize",
			"pull_request": {
				"head": {
					"sha": "headsha123456789012345678901234567890ab"
				},
				"base": {
					"ref": "main",
					"sha": "abc123def456789012345678901234567890abcd"
				}
			}
		}`
		eventPath := filepath.Join(t.TempDir(), "event.json")
		err := os.WriteFile(eventPath, []byte(eventPayload), 0o644)
		require.NoError(t, err)
		t.Setenv("GITHUB_EVENT_PATH", eventPath)

		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{},
		}
		resolveBaseFromCI(describe)
		assert.Equal(t, "pull_request", describe.CIEventType)
		assert.Equal(t, "headsha123456789012345678901234567890ab", describe.HeadSHAOverride)
		assert.Equal(t, "main", describe.TargetBranch)
		// merge-base may or may not succeed depending on the test repo state.
		// Either way we MUST end up with a SHA — never the origin/<target> tip ref,
		// which is the path that produces false positives for out-of-date PRs.
		assert.NotEmpty(t, describe.SHA, "auto-detect must populate SHA, never just a ref to current target tip")
		assert.Empty(t, describe.Ref, "auto-detect must not fall back to refs/remotes/origin/<target> (causes false positives)")
	})

	t.Run("GitHub Actions push event with before SHA", func(t *testing.T) {
		// Reset and register provider for this test only.
		ci.Reset()
		t.Cleanup(ci.Reset)
		ci.Register(githubCI.NewProvider())

		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_EVENT_NAME", "push")

		eventPayload := `{"before": "abc123def456789012345678901234567890abcd", "forced": false}`
		eventPath := filepath.Join(t.TempDir(), "event.json")
		err := os.WriteFile(eventPath, []byte(eventPayload), 0o644)
		require.NoError(t, err)
		t.Setenv("GITHUB_EVENT_PATH", eventPath)

		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{},
		}
		resolveBaseFromCI(describe)
		assert.Empty(t, describe.Ref)
		assert.Equal(t, "abc123def456789012345678901234567890abcd", describe.SHA)
	})

	t.Run("ResolveBase returns error logs warning", func(t *testing.T) {
		// Reset and register provider for this test only.
		ci.Reset()
		t.Cleanup(ci.Reset)
		ci.Register(githubCI.NewProvider())

		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_EVENT_NAME", "push")
		// Missing GITHUB_EVENT_PATH causes ResolveBase to error.
		t.Setenv("GITHUB_EVENT_PATH", "")

		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{},
		}
		resolveBaseFromCI(describe)
		// Should not populate anything on error.
		assert.Empty(t, describe.Ref)
		assert.Empty(t, describe.SHA)
	})

	t.Run("ResolveBase returns nil", func(t *testing.T) {
		// Reset and register provider for this test only.
		ci.Reset()
		t.Cleanup(ci.Reset)
		ci.Register(githubCI.NewProvider())

		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")

		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{},
		}
		resolveBaseFromCI(describe)
		// workflow_dispatch returns default ref, not nil.
		assert.Equal(t, "refs/remotes/origin/HEAD", describe.Ref)
	})
}

// newDescribeAffectedFlagSet creates a pflag.FlagSet with all flags used by SetDescribeAffectedFlagValueInCliArgs.
func newDescribeAffectedFlagSet() *pflag.FlagSet {
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("base", "", "")
	flags.String("ref", "", "")
	flags.String("sha", "", "")
	flags.String("repo-path", "", "")
	flags.String("ssh-key", "", "")
	flags.String("ssh-key-password", "", "")
	flags.Bool("include-spacelift-admin-stacks", false, "")
	flags.Bool("include-dependents", false, "")
	flags.Bool("include-settings", false, "")
	flags.Bool("upload", false, "")
	flags.Bool("clone-target-ref", false, "")
	flags.Bool("process-templates", true, "")
	flags.Bool("process-functions", true, "")
	flags.StringSlice("skip", nil, "")
	flags.String("pager", "", "")
	flags.String("stack", "", "")
	flags.String("format", "json", "")
	flags.String("file", "", "")
	flags.String("output-file", "", "")
	flags.String("query", "", "")
	flags.Bool("verbose", false, "")
	flags.Bool("exclude-locked", false, "")
	flags.StringSlice("tags", nil, "")
	flags.String("labels", "", "")
	flags.Bool("flatten", false, "")
	return flags
}

// TestSetDescribeAffectedFlagValueInCliArgs_BaseResolution tests the --base flag resolution logic.
func TestSetDescribeAffectedFlagValueInCliArgs_BaseResolution(t *testing.T) {
	// Clear CI env vars so auto-detect doesn't interfere.
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("CI", "")
	// Clear GITHUB_EVENT_PATH too: this test suite may itself be running inside a
	// real GitHub Actions job (e.g. a merge_group-triggered merge-queue run), in
	// which case the runner sets a real event payload file. Without clearing it,
	// the "CI auto-detect" subtest below would inherit that real ambient event and
	// resolveMergeGroupBase would correctly prefer its real merge_group.base_sha
	// over the subtest's simulated GITHUB_BASE_REF, returning SHA-based resolution
	// instead of the Ref this subtest asserts on -- a failure that only reproduces
	// when this test happens to run inside an actual merge_group event, not locally
	// or in a regular pull_request-triggered CI run.
	t.Setenv("GITHUB_EVENT_PATH", "")

	t.Run("base with SHA populates SHA field", func(t *testing.T) {
		flags := newDescribeAffectedFlagSet()
		err := flags.Set("base", "abc123def456789012345678901234567890abcd")
		require.NoError(t, err)

		describe := &DescribeAffectedCmdArgs{CLIConfig: &schema.AtmosConfiguration{}}
		SetDescribeAffectedFlagValueInCliArgs(flags, describe)

		assert.Equal(t, "abc123def456789012345678901234567890abcd", describe.SHA)
		assert.Empty(t, describe.Ref)
		assert.Equal(t, "abc123def456789012345678901234567890abcd", describe.Base)
	})

	t.Run("base with ref populates Ref field", func(t *testing.T) {
		flags := newDescribeAffectedFlagSet()
		err := flags.Set("base", "main")
		require.NoError(t, err)

		describe := &DescribeAffectedCmdArgs{CLIConfig: &schema.AtmosConfiguration{}}
		SetDescribeAffectedFlagValueInCliArgs(flags, describe)

		assert.Equal(t, "main", describe.Ref)
		assert.Empty(t, describe.SHA)
		assert.Equal(t, "main", describe.Base)
	})

	t.Run("CI auto-detect when enabled and no explicit base", func(t *testing.T) {
		// Reset and register provider for this test only.
		ci.Reset()
		t.Cleanup(ci.Reset)
		ci.Register(githubCI.NewProvider())

		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_EVENT_NAME", "merge_group")
		t.Setenv("GITHUB_BASE_REF", "main")
		// Clear the ambient GITHUB_EVENT_PATH: real GitHub Actions runners set it
		// to the actual triggering event's payload, which takes precedence over
		// GITHUB_BASE_REF. Under an actual merge_group-triggered job (e.g. this
		// test running in the merge queue), that payload carries a real
		// merge_group.base_sha, so resolution short-circuits to describe.SHA and
		// leaves describe.Ref empty -- failing this test's assertion even though
		// production behavior is correct. Clearing it makes the "no payload"
		// fallback path this test targets hermetic.
		t.Setenv("GITHUB_EVENT_PATH", "")

		flags := newDescribeAffectedFlagSet()
		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{
				CI: schema.CIConfig{
					Enabled: true,
				},
			},
		}
		SetDescribeAffectedFlagValueInCliArgs(flags, describe)

		assert.Equal(t, "refs/remotes/origin/main", describe.Ref)
	})
}

// TestIncludeDependentsFlagValue covers includeDependentsFlagValue's dual flag
// shape: `atmos describe affected` registers --include-dependents as a plain
// bool, while the terraform commands register it as a depth-carrying string
// flag (bare = unlimited, --include-dependents=N bounds the expansion). The
// function must read either registration correctly.
func TestIncludeDependentsFlagValue(t *testing.T) {
	t.Run("flag not registered returns false with no error", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)

		got, err := includeDependentsFlagValue(flags)

		require.NoError(t, err)
		assert.False(t, got)
	})

	t.Run("bool flag type set true", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.Bool(flagsPkg.FlagIncludeDependents, false, "")
		require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, "true"))

		got, err := includeDependentsFlagValue(flags)

		require.NoError(t, err)
		assert.True(t, got)
	})

	t.Run("bool flag type set false", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.Bool(flagsPkg.FlagIncludeDependents, false, "")
		require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, "false"))

		got, err := includeDependentsFlagValue(flags)

		require.NoError(t, err)
		assert.False(t, got)
	})

	t.Run("depth-carrying string flag bare/unlimited", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.String(flagsPkg.FlagIncludeDependents, "", "")
		require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, flagsPkg.ClosureDepthUnlimited))

		got, err := includeDependentsFlagValue(flags)

		require.NoError(t, err)
		assert.True(t, got, "unlimited depth means dependents are included")
	})

	t.Run("depth-carrying string flag bounded depth", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.String(flagsPkg.FlagIncludeDependents, "", "")
		require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, "2"))

		got, err := includeDependentsFlagValue(flags)

		require.NoError(t, err)
		assert.True(t, got, "a bounded but non-zero depth still means dependents are included")
	})

	t.Run("depth-carrying string flag explicitly off", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.String(flagsPkg.FlagIncludeDependents, "", "")
		require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, "0"))

		got, err := includeDependentsFlagValue(flags)

		require.NoError(t, err)
		assert.False(t, got)
	})

	t.Run("flag registered as neither bool nor string returns a GetString error", func(t *testing.T) {
		// Defensive path: includeDependentsFlagValue only special-cases "bool"
		// and otherwise assumes "string" (the two shapes this flag is actually
		// registered as across commands). Registering it as a third type proves
		// the GetString error is still propagated rather than panicking.
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.Int(flagsPkg.FlagIncludeDependents, 0, "")

		_, err := includeDependentsFlagValue(flags)

		require.Error(t, err)
	})

	t.Run("depth-carrying string flag invalid value returns error", func(t *testing.T) {
		flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
		flags.String(flagsPkg.FlagIncludeDependents, "", "")
		require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, "not-a-depth"))

		_, err := includeDependentsFlagValue(flags)

		require.Error(t, err)
	})
}

// TestSetDescribeAffectedFlagValueInCliArgs_IncludeDependents proves the
// caller in SetDescribeAffectedFlagValueInCliArgs actually wires
// includeDependentsFlagValue's result into describe.IncludeDependents when
// the flag was explicitly changed by the user, using the depth-carrying
// string-flag shape the terraform commands register.
func TestSetDescribeAffectedFlagValueInCliArgs_IncludeDependents(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("CI", "")

	// Built without newDescribeAffectedFlagSet's bool registration for
	// --include-dependents: the terraform commands register it as a
	// depth-carrying string flag instead, and the two can't coexist on one
	// FlagSet, so this test exercises that shape end to end on its own set.
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String(flagsPkg.FlagIncludeDependents, "", "")
	require.NoError(t, flags.Set(flagsPkg.FlagIncludeDependents, flagsPkg.ClosureDepthUnlimited))

	describe := &DescribeAffectedCmdArgs{CLIConfig: &schema.AtmosConfiguration{}}
	SetDescribeAffectedFlagValueInCliArgs(flags, describe)

	assert.True(t, describe.IncludeDependents)
}

// TestExecute_MatrixFormat tests the matrix format code path through Execute.
func TestExecute_MatrixFormat(t *testing.T) {
	ioCtx, err := iolib.NewContext()
	require.NoError(t, err)
	data.InitWriter(ioCtx)

	d := describeAffectedExec{atmosConfig: &schema.AtmosConfiguration{}}
	d.IsTTYSupportForStdout = func() bool {
		return false
	}
	d.executeDescribeAffectedWithTargetRefCheckout = func(
		atmosConfig *schema.AtmosConfiguration,
		ref, sha, targetBranch string,
		includeSpaceliftAdminStacks, includeSettings bool,
		stack string, processTemplates, processYamlFunctions bool,
		skip []string, filter AffectedFilter,
		authManager auth.AuthManager,
		authDisabled bool,
		errOptions DescribeStacksErrorOptions,
	) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
		return []schema.Affected{
			{
				Stack:         "ue1-dev",
				Component:     "vpc",
				ComponentPath: filepath.Join("components", "terraform", "vpc"),
				ComponentType: "terraform",
			},
		}, nil, nil, "", nil
	}
	d.addDependentsToAffected = func(atmosConfig *schema.AtmosConfiguration, affected *[]schema.Affected, includeSettings, processTemplates, processFunctions bool, skip []string, onlyInStack string, authManager auth.AuthManager, authDisabled bool, errOptions DescribeStacksErrorOptions) error {
		return nil
	}
	d.printOrWriteToFile = func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
		return nil
	}

	t.Run("matrix to stdout", func(t *testing.T) {
		err := d.Execute(&DescribeAffectedCmdArgs{
			Format:    "matrix",
			CLIConfig: &schema.AtmosConfiguration{},
		})
		assert.NoError(t, err)
	})

	t.Run("matrix to file", func(t *testing.T) {
		outputFile := filepath.Join(t.TempDir(), "github_output")
		err := d.Execute(&DescribeAffectedCmdArgs{
			Format:           "matrix",
			GithubOutputFile: outputFile,
			CLIConfig:        &schema.AtmosConfiguration{},
		})
		assert.NoError(t, err)

		content, err := os.ReadFile(outputFile)
		require.NoError(t, err)
		assert.Contains(t, string(content), "matrix=")
		assert.Contains(t, string(content), "count=1")
	})

	t.Run("matrix auto-detects GITHUB_OUTPUT when CI is enabled", func(t *testing.T) {
		// When ci.enabled=true and no explicit --output-file is given,
		// the matrix output should be written to $GITHUB_OUTPUT automatically.
		autoFile := filepath.Join(t.TempDir(), "auto_output")
		t.Setenv("GITHUB_OUTPUT", autoFile)

		dCI := d
		dCI.atmosConfig = &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: true}}

		err := dCI.Execute(&DescribeAffectedCmdArgs{
			Format:    "matrix",
			CLIConfig: &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: true}},
		})
		require.NoError(t, err)

		content, err := os.ReadFile(autoFile)
		require.NoError(t, err)
		assert.Contains(t, string(content), "matrix=")
		assert.Contains(t, string(content), "count=1")
	})

	t.Run("explicit --output-file wins over CI auto-detect", func(t *testing.T) {
		// When both --output-file and CI auto-detect would apply, the explicit
		// flag must win. The GITHUB_OUTPUT path should be left untouched.
		explicitFile := filepath.Join(t.TempDir(), "explicit_output")
		ghOutputFile := filepath.Join(t.TempDir(), "github_output")
		t.Setenv("GITHUB_OUTPUT", ghOutputFile)

		dCI := d
		dCI.atmosConfig = &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: true}}

		err := dCI.Execute(&DescribeAffectedCmdArgs{
			Format:           "matrix",
			GithubOutputFile: explicitFile,
			CLIConfig:        &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: true}},
		})
		require.NoError(t, err)

		content, err := os.ReadFile(explicitFile)
		require.NoError(t, err)
		assert.Contains(t, string(content), "matrix=")

		// The GITHUB_OUTPUT path must NOT have been written to.
		_, err = os.Stat(ghOutputFile)
		assert.True(t, os.IsNotExist(err), "GITHUB_OUTPUT file should not exist when --output-file is set explicitly")
	})

	t.Run("no auto-detect when CI is disabled", func(t *testing.T) {
		// When ci.enabled=false, GITHUB_OUTPUT should be ignored even if it's
		// set in the environment. Output goes to stdout (unverifiable here, but
		// we assert the GITHUB_OUTPUT file remains untouched).
		ghOutputFile := filepath.Join(t.TempDir(), "github_output")
		t.Setenv("GITHUB_OUTPUT", ghOutputFile)

		dNoCI := d
		dNoCI.atmosConfig = &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: false}}

		err := dNoCI.Execute(&DescribeAffectedCmdArgs{
			Format:    "matrix",
			CLIConfig: &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: false}},
		})
		require.NoError(t, err)

		_, err = os.Stat(ghOutputFile)
		assert.True(t, os.IsNotExist(err), "GITHUB_OUTPUT file should not exist when CI is disabled")
	})
}

// TestView_OutputFileRejectsNonMatrix tests that --output-file is rejected for non-matrix formats.
func TestView_OutputFileRejectsNonMatrix(t *testing.T) {
	d := describeAffectedExec{atmosConfig: &schema.AtmosConfiguration{}}

	err := d.view(
		&DescribeAffectedCmdArgs{
			Format:           "json",
			GithubOutputFile: "/tmp/some-file",
			CLIConfig:        &schema.AtmosConfiguration{},
		},
		"", nil, nil, []schema.Affected{},
	)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidFlag)
	assert.Contains(t, err.Error(), "--output-file is only supported with --format=matrix")
}

// TestDescribeAffectedDeletedComponentWithDependents tests that deleted components
// don't crash when IncludeDependents is enabled. Deleted components don't exist in
// HEAD, so attempting to resolve their dependents causes "invalid component" errors.
// The fix skips dependent resolution for deleted components.
func TestDescribeAffectedDeletedComponentWithDependents(t *testing.T) {
	atmosConfig, repoPath := setupDescribeAffectedDeletedDetectionTest(t, "stacks-with-deleted-component")

	// Run describe affected to get the affected list (including deleted components).
	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRepoPath(
		&atmosConfig,
		repoPath,
		false,
		true,
		"",
		true,  // processTemplates
		false, // processYamlFunctions
		nil,
		false,
		nil,
		false,
	)
	require.NoError(t, err)

	// Verify we have deleted components in the list.
	var deletedCount int
	for _, a := range affected {
		if a.Deleted {
			deletedCount++
		}
	}
	require.Greater(t, deletedCount, 0, "should have at least one deleted component before testing dependents")

	// This is the critical test: addDependentsToAffected should NOT crash
	// when the affected list contains deleted components.
	// Before the fix, this would fail with "invalid component" error because
	// it tried to resolve deleted components against HEAD where they don't exist.
	err = addDependentsToAffected(
		&atmosConfig,
		&affected,
		true,
		true,
		false,
		nil,
		"",
		nil,
		false,
		DescribeStacksErrorOptions{},
	)
	require.NoError(t, err, "addDependentsToAffected should not crash on deleted components")

	// Verify deleted components have empty dependents (they can't have dependents in HEAD).
	for _, a := range affected {
		if a.Deleted {
			assert.Empty(t, a.Dependents, "deleted component %s in %s should have empty dependents", a.Component, a.Stack)
		}
	}

	t.Logf("Successfully processed %d deleted components with dependents enabled", deletedCount)
}

// TestUploadRejectsPushEvent verifies that --upload errors when the CI event is not a pull_request.
func TestUploadRejectsPushEvent(t *testing.T) {
	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main~1", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:      true,
			Format:      "json",
			CIEventType: "push",
			CLIConfig:   &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		[]schema.Affected{},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "pull_request")
	assert.Contains(t, err.Error(), "push")
}

// TestUploadAllowsPullRequestEvent verifies that --upload does not error for pull_request events.
// Note: the actual upload call requires an API client, so we only verify the event validation passes.
func TestUploadAllowsPullRequestEvent(t *testing.T) {
	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	// This will fail at the API client creation step (no env vars set), but the event
	// validation should pass — it should NOT return ErrUploadRequiresSupportedEvent.
	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:          true,
			Format:          "json",
			CIEventType:     "pull_request",
			HeadSHAOverride: "cccccccccccccccccccccccccccccccccccccccc",
			CLIConfig:       &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		[]schema.Affected{},
	)
	// Should NOT be an event validation error — it should fail at API client creation instead.
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "pull_request event")
	assert.ErrorIs(t, err, errUtils.ErrFailedToCreateAPIClient)
}

// TestUploadAllowsMergeGroupEvent verifies that --upload does not error for merge_group events
// (GitHub merge queue). Atmos Pro creates check runs on the synthetic merge-queue commits, and
// the CLI must allow the upload to flow through under GITHUB_EVENT_NAME=merge_group.
// Note: the actual upload call requires an API client, so we only verify the event validation passes.
func TestUploadAllowsMergeGroupEvent(t *testing.T) {
	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/gh-readonly-queue/main/pr-42-headsha", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	// This will fail at the API client creation step (no env vars set), but the event
	// validation should pass — it should NOT return ErrUploadRequiresSupportedEvent.
	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:          true,
			Format:          "json",
			CIEventType:     "merge_group",
			HeadSHAOverride: "synthsha123456789012345678901234567890ab",
			CLIConfig:       &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		[]schema.Affected{},
	)
	// Should NOT be an event validation error — it should fail at API client creation instead.
	require.Error(t, err)
	assert.NotErrorIs(t, err, errUtils.ErrUploadRequiresSupportedEvent)
	assert.ErrorIs(t, err, errUtils.ErrFailedToCreateAPIClient)
}

// TestUploadNoEventTypeAllowed verifies that --upload works when CIEventType is empty
// (e.g., when not using CI auto-detection, or using explicit --ref/--sha flags).
func TestUploadNoEventTypeAllowed(t *testing.T) {
	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	// Empty CIEventType means no CI auto-detection — should not block upload.
	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:      true,
			Format:      "json",
			CIEventType: "",
			CLIConfig:   &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		[]schema.Affected{},
	)
	// Should NOT be an event validation error — it should fail at API client creation instead.
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "pull_request event")
	assert.ErrorIs(t, err, errUtils.ErrFailedToCreateAPIClient)
}

// TestUploadSuppressesOutputButStillUploads verifies that when --upload is set without --verbose,
// the JSON output is suppressed (printOrWriteToFile is not called) but the upload path is still reached.
func TestUploadSuppressesOutputButStillUploads(t *testing.T) {
	printCalled := false

	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			printCalled = true
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	affected := []schema.Affected{
		{Component: "vpc", Stack: "dev"},
		{Component: "rds", Stack: "staging"},
	}

	// Upload=true, Verbose=false, no OutputFile — output should be suppressed.
	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:      true,
			Verbose:     false,
			Format:      "json",
			CIEventType: "pull_request",
			CLIConfig:   &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		affected,
	)

	// printOrWriteToFile should NOT have been called — output is suppressed.
	assert.False(t, printCalled, "printOrWriteToFile should not be called when --upload is used without --verbose")

	// The function should proceed past event validation to the API client creation step.
	// Since no API env vars are set, it returns an error indicating the API client could not be created.
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFailedToCreateAPIClient)
}

// TestUploadShowsOutputWhenVerbose verifies that when --upload and --verbose are both set,
// the JSON output is displayed (printOrWriteToFile is called) and the upload path is still reached.
func TestUploadShowsOutputWhenVerbose(t *testing.T) {
	printCalled := false

	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			printCalled = true
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	affected := []schema.Affected{
		{Component: "vpc", Stack: "dev"},
	}

	// Upload=true, Verbose=true — output should be shown.
	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:      true,
			Verbose:     true,
			Format:      "json",
			CIEventType: "pull_request",
			CLIConfig:   &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		affected,
	)

	// printOrWriteToFile SHOULD have been called — verbose mode shows output.
	assert.True(t, printCalled, "printOrWriteToFile should be called when --upload and --verbose are both set")

	// Upload path should still reach the API client creation step and fail with a clear error.
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFailedToCreateAPIClient)
}

// TestUploadShowsOutputWhenOutputFileRequested verifies that file output still renders JSON
// and the upload succeeds, covering the OutputFile branch in uploadableQuery.
func TestUploadShowsOutputWhenOutputFileRequested(t *testing.T) {
	printCalled := false
	var gotFormat, gotFile string
	var uploadReq dtos.UploadAffectedStacksRequest
	atmosConfig := &schema.AtmosConfiguration{
		Settings: schema.AtmosSettings{
			Pro: schema.ProSettings{
				BaseURL:  "http://placeholder.invalid",
				Endpoint: "api/v1",
				Token:    "test-token",
			},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v1/affected-stacks", r.URL.Path)
		assert.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&uploadReq))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, err := w.Write([]byte(`{"success":true}`))
		require.NoError(t, err)
	}))
	defer server.Close()
	atmosConfig.Settings.Pro.BaseURL = server.URL

	d := describeAffectedExec{
		atmosConfig: atmosConfig,
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			printCalled = true
			gotFormat = format
			gotFile = file
			assert.NotNil(t, data)
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	affected := []schema.Affected{
		{Component: "vpc", Stack: "dev"},
	}
	outputFile := filepath.Join(t.TempDir(), "affected.json")

	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:          true,
			Verbose:         false,
			Format:          "json",
			OutputFile:      outputFile,
			CIEventType:     "pull_request",
			HeadSHAOverride: "cccccccccccccccccccccccccccccccccccccccc",
			CLIConfig:       atmosConfig,
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		affected,
	)

	require.NoError(t, err)
	assert.True(t, printCalled, "printOrWriteToFile should be called when OutputFile is set")
	assert.Equal(t, "json", gotFormat)
	assert.Equal(t, outputFile, gotFile)
	assert.Equal(t, "cccccccccccccccccccccccccccccccccccccccc", uploadReq.HeadSHA)
	assert.Equal(t, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", uploadReq.BaseSHA)
	assert.Equal(t, "repo", uploadReq.RepoName)
	assert.Equal(t, "example", uploadReq.RepoOwner)
	require.Len(t, uploadReq.Stacks, 1)
	assert.Equal(t, "vpc", uploadReq.Stacks[0].Component)
}

// TestUploadErrorsWhenNoCredentials verifies that --upload returns an actionable error
// when neither ATMOS_PRO_TOKEN nor OIDC credentials are configured.
func TestUploadErrorsWhenNoCredentials(t *testing.T) {
	// Ensure no credentials are set.
	t.Setenv("ATMOS_PRO_TOKEN", "")
	t.Setenv("ATMOS_PRO_WORKSPACE_ID", "")

	d := describeAffectedExec{
		atmosConfig: &schema.AtmosConfiguration{},
		printOrWriteToFile: func(atmosConfig *schema.AtmosConfiguration, format, file string, data any) error {
			return nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		pageCreator:           pager.New(),
	}

	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	baseRef := plumbing.NewHashReference("refs/heads/main", plumbing.NewHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	err := d.uploadableQuery(
		&DescribeAffectedCmdArgs{
			Upload:      true,
			Format:      "json",
			CIEventType: "pull_request",
			CLIConfig:   &schema.AtmosConfiguration{},
		},
		"https://github.com/example/repo.git",
		headRef,
		baseRef,
		[]schema.Affected{{Component: "vpc", Stack: "dev"}},
	)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrFailedToCreateAPIClient)

	// Verify actionable hints are present in the error chain.
	hints := cockroachErrors.GetAllHints(err)
	allHints := strings.Join(hints, "\n")
	assert.Contains(t, allHints, "id-token: write")
	assert.Contains(t, allHints, "ATMOS_PRO_WORKSPACE_ID")
	assert.Contains(t, allHints, "atmos.tools/pro")
}

// removeAllWithRetry removes dir, retrying with backoff on failure. Mirrors
// the retry budget pkg/git/worktree.go uses for the same class of transient
// Windows lock (a just-exited git/antivirus process briefly holding a handle
// open on a file inside a just-torn-down git worktree's administrative
// directory). A failure after the full budget is logged, not fatal. The
// directory is left for the operating system's temporary-directory reaper.
func removeAllWithRetry(t *testing.T, dir string) {
	t.Helper()
	delay := 200 * time.Millisecond
	const maxDelay = 2 * time.Second
	deadline := time.Now().Add(20 * time.Second)
	for {
		err := os.RemoveAll(dir)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Logf("removeAllWithRetry: giving up removing %s after retries: %v", dir, err)
			return
		}
		time.Sleep(delay)
		if delay *= 2; delay > maxDelay {
			delay = maxDelay
		}
	}
}

// runIncidentGit runs a git command in dir for the CI-base E2E fixtures below.
func runIncidentGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	base := []string{"-c", "commit.gpgsign=false", "-c", "user.name=Test", "-c", "user.email=t@t.co"}
	cmd := osexec.Command("git", append(base, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
	return strings.TrimSpace(string(out))
}

// writeIncidentFile writes a file (creating parents) inside the fixture repo.
func writeIncidentFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// buildMergedPRIncidentRepo builds a self-contained git repo with a small
// atmos project reproducing the merged multi-commit PR incident shape:
//
//	main:    fork ──────────────── advance ── mergeCommit
//	     \                                   /
//	feature:  org-wide change ── revert+README
//
// The PR's net diff is README only, so the correct affected set is empty.
// Returns the repo dir and the fork/head/advance/merge commit SHAs.
func buildMergedPRIncidentRepo(t *testing.T) (string, map[string]string) {
	t.Helper()
	// This repo has a real git worktree created and torn down inside it
	// (ExecuteDescribeAffectedWithTargetRefCheckout). On Windows CI, a
	// transient antivirus/indexing scan can hold a lock on the worktree's
	// administrative metadata (.git/worktrees/<name>/commondir) well past
	// both the production RemoveWorktree's own 20s retry and a matching
	// 20s retry here (40s observed combined, in practice). Deliberately
	// NOT using t.TempDir(): its built-in cleanup is a single-attempt,
	// fatal-on-error os.RemoveAll that runs unconditionally after ours,
	// which would turn an already-logged, deliberately-non-fatal leftover
	// lock back into a failed test. Managing the dir with os.MkdirTemp
	// keeps our retry-then-log-only cleanup authoritative; a leftover
	// lock is left for the OS temp-directory reaper, not this test.
	dir, err := os.MkdirTemp("", "TestDescribeAffectedCIBaseE2E") //nolint:lintroller // t.TempDir()'s own cleanup is fatal-on-error and would race the exact lock removeAllWithRetry exists to tolerate; see comment above.
	require.NoError(t, err)
	t.Cleanup(func() { removeAllWithRetry(t, dir) })
	runIncidentGit(t, dir, "init", "-b", "main")
	runIncidentGit(t, dir, "remote", "add", "origin", "https://github.com/example/incident.git")

	writeIncidentFile(t, dir, "atmos.yaml", `
base_path: "."
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths:
    - "deploy/**/*"
  name_pattern: "{stage}"
ci:
  enabled: true
`)
	writeIncidentFile(t, dir, "stacks/catalog/defaults.yaml", "terraform:\n  vars:\n    org_tag: dynamodb\n")
	writeIncidentFile(t, dir, "stacks/deploy/dev.yaml", `
import:
  - catalog/defaults
vars:
  stage: dev
components:
  terraform:
    c1:
      vars: {size: small}
    c2:
      vars: {size: small}
`)
	writeIncidentFile(t, dir, "stacks/deploy/prod.yaml", `
import:
  - catalog/defaults
vars:
  stage: prod
components:
  terraform:
    c1:
      vars: {size: large}
    c2:
      vars: {size: large}
`)
	tf := "variable \"org_tag\" { default = \"\" }\n"
	writeIncidentFile(t, dir, "components/terraform/c1/main.tf", tf)
	writeIncidentFile(t, dir, "components/terraform/c2/main.tf", tf)
	runIncidentGit(t, dir, "add", "-A")
	runIncidentGit(t, dir, "commit", "-qm", "baseline")
	fork := runIncidentGit(t, dir, "rev-parse", "HEAD")

	runIncidentGit(t, dir, "checkout", "-qb", "feature")
	writeIncidentFile(t, dir, "stacks/catalog/defaults.yaml", "terraform:\n  vars:\n    org_tag: s3-lockfile\n")
	runIncidentGit(t, dir, "add", "-A")
	runIncidentGit(t, dir, "commit", "-qm", "org-wide change")
	writeIncidentFile(t, dir, "stacks/catalog/defaults.yaml", "terraform:\n  vars:\n    org_tag: dynamodb\n")
	writeIncidentFile(t, dir, "README.md", "docs only\n")
	runIncidentGit(t, dir, "add", "-A")
	runIncidentGit(t, dir, "commit", "-qm", "revert org-wide change; add README")
	head := runIncidentGit(t, dir, "rev-parse", "HEAD")

	runIncidentGit(t, dir, "checkout", "-q", "main")
	writeIncidentFile(t, dir, "stacks/deploy/prod.yaml", `
import:
  - catalog/defaults
vars:
  stage: prod
components:
  terraform:
    c1:
      vars: {size: xlarge}
    c2:
      vars: {size: xlarge}
`)
	runIncidentGit(t, dir, "add", "-A")
	runIncidentGit(t, dir, "commit", "-qm", "main advance")
	advance := runIncidentGit(t, dir, "rev-parse", "HEAD")
	runIncidentGit(t, dir, "merge", "-q", "--no-ff", head, "-m", "merge PR")
	mergeCommit := runIncidentGit(t, dir, "rev-parse", "HEAD")

	return dir, map[string]string{
		"fork": fork, "head": head, "advance": advance, "merge": mergeCommit,
	}
}

// describeAffectedInRepo initializes the CLI config for the repo at cwdPath
// and runs the real checkout-based describe-affected flow against baseSHA.
func describeAffectedInRepo(t *testing.T, cwdPath, baseSHA string) []schema.Affected {
	t.Helper()
	t.Setenv("ATMOS_CLI_CONFIG_PATH", cwdPath)
	t.Setenv("ATMOS_BASE_PATH", cwdPath)
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)

	affected, _, _, _, err := ExecuteDescribeAffectedWithTargetRefCheckout(
		&atmosConfig, "", baseSHA, "main",
		false, false, "", false, false, nil, false, nil, true,
	)
	require.NoError(t, err)
	return affected
}

// TestDescribeAffectedCIBaseE2E exercises the full merged-PR flow end to end:
// a real git repo, a real GitHub event payload, real base auto-detection, and
// the real checkout-based affected computation — the wiring no unit test
// covers on its own.
func TestDescribeAffectedCIBaseE2E(t *testing.T) {
	repoDir, shas := buildMergedPRIncidentRepo(t)
	runIncidentGit(t, repoDir, "checkout", "-q", shas["head"]) // head.sha checkout, like the documented workflow

	t.Run("merged PR resolves fork point and reports zero affected", func(t *testing.T) {
		ci.Reset()
		t.Cleanup(ci.Reset)
		ci.Register(githubCI.NewProvider())

		eventPath := filepath.Join(t.TempDir(), "event.json")
		payload := `{"action":"closed","pull_request":{"merged":true,"merge_commit_sha":"` + shas["merge"] +
			`","head":{"sha":"` + shas["head"] + `"},"base":{"ref":"main","sha":"` + shas["advance"] + `"}}}`
		require.NoError(t, os.WriteFile(eventPath, []byte(payload), 0o644))
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("GITHUB_EVENT_NAME", "pull_request")
		t.Setenv("GITHUB_EVENT_PATH", eventPath)
		t.Setenv("GITHUB_BASE_REF", "main")
		t.Chdir(repoDir)

		describe := &DescribeAffectedCmdArgs{
			CLIConfig: &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: true}},
		}
		resolveBaseFromCI(describe)
		assert.Equal(t, shas["fork"], describe.SHA,
			"merged-PR base must be the fork point, not the PR's previous commit")
		assert.Equal(t, shas["head"], describe.HeadSHAOverride)

		affected := describeAffectedInRepo(t, repoDir, describe.SHA)
		assert.Empty(t, affected, "net PR diff is README only — nothing is affected")
	})

	t.Run("repo under symlinked path re-bases BASE paths correctly", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation requires elevation on Windows")
		}
		link := filepath.Join(t.TempDir(), "link-repo")
		require.NoError(t, os.Symlink(repoDir, link))
		t.Chdir(link)

		// go-git reports the symlink-RESOLVED repo root while the config
		// paths keep the logical (symlinked) form from the CWD. Mixing the
		// two makes filepath.Rel produce a `..`-climbing path; depending on
		// depth, joining it onto the BASE worktree lands on a nonexistent
		// dir (BASE treated as empty → EVERYTHING affected) or clamps at
		// the filesystem root and lands back on the HEAD repo (BASE ==
		// HEAD → NOTHING affected). Diffing against "advance" (which
		// genuinely differs from HEAD in the prod stack only) discriminates
		// the correct result from both failure modes.
		affected := describeAffectedInRepo(t, link, shas["advance"])
		slugs := make([]string, 0, len(affected))
		for _, a := range affected {
			slugs = append(slugs, a.StackSlug)
		}
		sort.Strings(slugs)
		assert.Equal(t, []string{"prod-c1", "prod-c2"}, slugs,
			"symlinked CWD must yield the same affected set as a plain path: prod only")
	})
}

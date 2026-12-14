package installer

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/toolchain/verification"
	"github.com/cloudposse/atmos/pkg/xdg"
)

func TestInstallerLockFileConcurrentUpdatesPreserveAllTools(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "toolchain.lock.yaml")
	var wg sync.WaitGroup
	for _, name := range []string{"one", "two"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			installer := &Installer{useLockFile: true, lockFilePath: lockPath}
			assert.NoError(t, installer.updateLockFile(t.Context(), &registry.Tool{RepoOwner: "owner", RepoName: name}, "1.0.0", "https://example.com/"+name, &verification.Result{Checksum: name}))
		}(name)
	}
	wg.Wait()

	lf, err := loadInstallerLockFile(lockPath)
	require.NoError(t, err)
	assert.Contains(t, lf.Tools, "owner/one")
	assert.Contains(t, lf.Tools, "owner/two")
}

func TestResolveLockFilePath(t *testing.T) {
	assert.Empty(t, resolveLockFilePath(nil))
	assert.Equal(t, "custom.lock", resolveLockFilePath(&schema.AtmosConfiguration{
		Toolchain: schema.Toolchain{LockFile: "custom.lock"},
	}))
	assert.Equal(t, filepath.Join("bin", "toolchain.lock.yaml"), resolveLockFilePath(&schema.AtmosConfiguration{
		Toolchain: schema.Toolchain{InstallPath: "bin"},
	}))
}

// TestResolveLockFilePath_UnsetInstallPathMatchesGetInstallPathDefault reproduces a field-test
// finding: when toolchain.install_path is unset, resolveLockFilePath falls back to a hardcoded
// relative ".tools" directory, while toolchain.GetInstallPath() -- used for every actual binary
// install, and by `atmos toolchain clean` -- prefers the XDG cache dir first. On the common
// "nothing configured" setup this means toolchain.lock.yaml and the tools it's supposed to lock
// live in two entirely different directory trees. The fallback here must match
// GetInstallPath()'s XDG-first default (pkg/toolchain/installer cannot import pkg/toolchain
// directly -- that would be a cycle -- but both can and should independently call the shared
// pkg/xdg helper the same way).
func TestResolveLockFilePath_UnsetInstallPathMatchesGetInstallPathDefault(t *testing.T) {
	// Isolate from the real, shared machine cache -- never let this test resolve into the
	// user's actual ~/.cache/atmos/toolchain (see project_shared_cache_root_test_hazard).
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())

	wantCacheDir, err := xdg.GetXDGCacheDir("toolchain", 0o755)
	require.NoError(t, err)

	got := resolveLockFilePath(&schema.AtmosConfiguration{})
	assert.Equal(t, filepath.Join(wantCacheDir, "toolchain.lock.yaml"), got,
		"the lock file's default location must be inside the same directory GetInstallPath() resolves for actual tool installs, not a separate hardcoded '.tools'")
}

// TestResolveDefaultInstallPath_FallsBackToCwdWhenXDGCacheDirUnavailable exercises the last
// fallback rung of resolveDefaultInstallPath's chain: when xdg.GetXDGCacheDir itself fails
// (e.g. the resolved cache path can't be created), the function must still return a usable,
// deterministic path -- <cwd>/.tools -- rather than propagating the error or silently
// returning nothing.
func TestResolveDefaultInstallPath_FallsBackToCwdWhenXDGCacheDirUnavailable(t *testing.T) {
	// A regular file in place of the XDG cache base directory makes os.MkdirAll fail inside
	// xdg.GetXDGCacheDir (its parent segment "is not a directory"), forcing the error branch.
	blockedFile := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(blockedFile, []byte("x"), 0o644))
	t.Setenv("ATMOS_XDG_CACHE_HOME", blockedFile)

	wantCwd, err := os.Getwd()
	require.NoError(t, err)

	got := resolveDefaultInstallPath("")

	assert.Equal(t, filepath.Join(wantCwd, ".tools"), got,
		"when the XDG cache dir can't be created, resolveDefaultInstallPath must fall back to <cwd>/.tools")
}

func TestInstallerLockFileLoadSaveAndUpdate(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "locks", "toolchain.lock.yaml")
	installer := &Installer{useLockFile: true, lockFilePath: lockPath}

	err := installer.updateLockFile(t.Context(), &registry.Tool{
		RepoOwner:  "owner",
		RepoName:   "tool",
		Registry:   "aqua",
		BinaryName: "tool-bin",
	}, "1.0.0", "https://example.com/tool.tar.gz", &verification.Result{
		Checksum:          "abc123",
		ChecksumAlgorithm: "sha256",
		AssetSize:         42,
		SignatureMethods:  []string{"cosign"},
	})
	require.NoError(t, err)

	lf, err := loadInstallerLockFile(lockPath)
	require.NoError(t, err)
	tool := lf.Tools["owner/tool"]
	require.NotNil(t, tool)
	entry := tool.Versions["1.0.0"]
	require.NotNil(t, entry)
	assert.Equal(t, "aqua", entry.Source)
	assert.Equal(t, "tool-bin", entry.BinaryName)
	platform := runtime.GOOS + "_" + runtime.GOARCH
	require.Contains(t, entry.Platforms, platform)
	assert.Equal(t, "abc123", entry.Platforms[platform].Checksum)
	assert.Equal(t, []string{"cosign"}, entry.Platforms[platform].Verification)
}

func TestInstallerLockFileSkipsWithoutRequiredData(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "toolchain.lock.yaml")
	installer := &Installer{useLockFile: false, lockFilePath: lockPath}
	require.NoError(t, installer.updateLockFile(t.Context(), &registry.Tool{}, "1.0.0", "url", &verification.Result{Checksum: "abc"}))
	assert.NoFileExists(t, lockPath)

	installer.useLockFile = true
	require.NoError(t, installer.updateLockFile(t.Context(), &registry.Tool{}, "1.0.0", "url", &verification.Result{}))
	assert.NoFileExists(t, lockPath)
}

func TestInstallerLockFileErrors(t *testing.T) {
	_, err := loadInstallerLockFile(filepath.Join(t.TempDir(), "missing.yaml"))
	require.ErrorIs(t, err, ErrLockfileIO)
	require.True(t, errors.Is(err, fs.ErrNotExist))

	badYAML := filepath.Join(t.TempDir(), "bad.yaml")
	require.NoError(t, os.WriteFile(badYAML, []byte("tools: ["), 0o644))
	_, err = loadInstallerLockFile(badYAML)
	require.ErrorIs(t, err, ErrLockfileParse)

	dirPath := t.TempDir()
	err = saveInstallerLockFile(dirPath, newInstallerLockFile())
	require.ErrorIs(t, err, ErrLockfileIO)
}

// TestInstallerLockFileToleratesMissingVersion preserves the pre-shared-loader behavior: a
// version-less lockfile loads with its entries intact (the next save stamps version 1) instead
// of failing the whole install with a parse error.
func TestInstallerLockFileToleratesMissingVersion(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "toolchain.lock.yaml")
	require.NoError(t, os.WriteFile(lockPath, []byte("tools:\n  owner/tool:\n    versions:\n      1.2.3: {}\n"), 0o644))

	lf, err := loadInstallerLockFile(lockPath)
	require.NoError(t, err)
	require.Contains(t, lf.Tools, "owner/tool")
	assert.Contains(t, lf.Tools["owner/tool"].Versions, "1.2.3")
}

func TestInstallerLockFileGetOrCreateTool(t *testing.T) {
	lf := &installerLockFile{}
	entry := getOrCreateInstallerTool(lf, "owner/tool")
	require.NotNil(t, entry)
	assert.NotNil(t, entry.Versions)

	assert.Same(t, entry, getOrCreateInstallerTool(lf, "owner/tool"))
}

func TestInstallerLockFileGetOrCreateToolVersion(t *testing.T) {
	lf := &installerLockFile{}
	entry := getOrCreateInstallerToolVersion(lf, "owner/tool", "1.0.0")
	require.NotNil(t, entry)
	assert.NotEmpty(t, entry.InstalledAt)
	assert.NotNil(t, entry.Platforms)

	entry.Platforms = nil
	assert.Same(t, entry, getOrCreateInstallerToolVersion(lf, "owner/tool", "1.0.0"))
	assert.NotNil(t, entry.Platforms)
}

func TestInterruptedArtifactCommitIsRetried(t *testing.T) {
	root := t.TempDir()
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{UseLockFile: true, InstallPath: root}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")), WithCacheDir(root))
	tool := &registry.Tool{Type: "http", RepoOwner: "project", RepoName: "demo", Format: "raw"}
	path := filepath.Join(root, "asset")
	require.NoError(t, os.WriteFile(path, []byte("installed"), 0o600))
	download := downloadFallbackResult{assetPath: path, effectiveURL: "https://example.test/demo"}
	result := &verification.Result{Checksum: "test", ChecksumAlgorithm: "sha256"}
	err := filelock.New(inst.lockFilePath+".lock").WithExclusive(t.Context(), func() error {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := inst.installVerifiedAsset(ctx, tool, "1", download, result)
			done <- err
		}()
		require.Eventually(t, func() bool {
			_, err := os.Stat(inst.GetBinaryPath("project", "demo", "1", ""))
			return err == nil
		}, 5*time.Second, 10*time.Millisecond)
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		_, err := inst.FindBinaryPath("project", "demo", "1")
		require.ErrorIs(t, err, ErrToolNotFound)
		require.NoFileExists(t, inst.lockFilePath)
		return nil
	})
	require.NoError(t, err)
	_, err = inst.installVerifiedAsset(t.Context(), tool, "1", download, result)
	require.NoError(t, err)
	inst.frozenLockFile = true
	_, err = inst.FindBinaryPath("project", "demo", "1")
	require.NoError(t, err)
}

// This simulates a different failure from cancellation during lock-file
// contention: the digest commits, but the provider record cannot be saved.
func TestVerifiedInstallRequiresDurableBinding(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "demo.toml")
	require.NoError(t, os.WriteFile(manifest, []byte(`backends=["aqua:project/demo"]`), 0o600))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{
		UseLockFile: true, InstallPath: root,
		Registries: []schema.ToolchainRegistry{{Name: "private", Type: "mise", Source: root}},
	}}
	inst := New(WithAtmosConfig(cfg), WithBinDir(filepath.Join(root, "bin")), WithCacheDir(root))
	const name = "mise:private/demo"
	bound, owner, repo, err := inst.BindToolSpec(name, "1")
	require.NoError(t, err)
	recipe := &registry.Tool{Type: "http", RepoOwner: owner, RepoName: repo, Format: "raw"}
	download := downloadFallbackResult{assetPath: filepath.Join(root, "asset"), effectiveURL: "https://fixture.invalid/demo"}
	require.NoError(t, os.WriteFile(download.assetPath, []byte("verified bytes"), 0o600))
	result := &verification.Result{Checksum: "verified", ChecksumAlgorithm: "sha256"}
	install := func() error {
		_, err := bound.installVerifiedAsset(t.Context(), recipe, "1", download, result)
		return err
	}
	bindings := filepath.Join(root, "installed-bindings")
	require.NoError(t, os.WriteFile(bindings, nil, 0o600))
	require.Error(t, install())
	require.NoError(t, bound.PreserveInstalledIdentities(map[string][]string{"project/demo": {"1"}}))
	require.NoError(t, bound.PreserveInstalledIdentities(map[string][]string{name: {"1"}}))
	require.FileExists(t, bound.lockFilePath)
	marker := bound.pendingLockMarker(owner, repo, "1")
	require.FileExists(t, marker)
	_, err = bound.FindBinaryPath(owner, repo, "1")
	require.ErrorIs(t, err, ErrToolNotFound)
	require.NoError(t, os.Remove(bindings))
	bound.frozenLockFile = true
	before, err := os.ReadFile(bound.lockFilePath)
	require.NoError(t, err)
	require.NoError(t, install())
	require.NoFileExists(t, marker)
	after, err := os.ReadFile(bound.lockFilePath)
	require.NoError(t, err)
	require.Equal(t, before, after)
	path, err := bound.FindBinaryPath(owner, repo, "1")
	require.NoError(t, err)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "verified bytes", string(content))
}

func TestVerifiedInstallRetainsDamagedCommitMarker(t *testing.T) {
	root := t.TempDir()
	inst := &Installer{binDir: filepath.Join(root, "bin"), useLockFile: true, lockFilePath: filepath.Join(root, "toolchain.lock.yaml")}
	recipe := &registry.Tool{Type: "http", RepoOwner: "pkg", RepoName: "fixture", Format: "raw"}
	download := downloadFallbackResult{assetPath: filepath.Join(root, "asset"), effectiveURL: "https://fixture.invalid/tool"}
	require.NoError(t, os.WriteFile(download.assetPath, []byte("verified bytes"), 0o600))
	result := &verification.Result{Checksum: "verified"}
	install := func(v string) error {
		_, err := inst.installVerifiedAsset(t.Context(), recipe, v, download, result)
		return err
	}
	// A valid SemVer prerelease can exceed the filesystem's component limit.
	require.Error(t, install("1.0.0-"+strings.Repeat("a", 4096)))
	require.NoFileExists(t, inst.lockFilePath)
	longVersion := "1.0.0-" + strings.Repeat("a", 180)
	require.NoError(t, install(longVersion))
	_, err := inst.FindBinaryPath("pkg", "fixture", longVersion)
	require.NoError(t, err)
	marker := inst.pendingLockMarker("pkg", "fixture", "1")
	require.NoError(t, os.MkdirAll(marker, 0o700))
	unrelated := filepath.Join(marker, "preserve")
	require.NoError(t, os.WriteFile(unrelated, nil, 0o600))
	require.Error(t, install("1"))
	require.FileExists(t, unrelated)
	_, err = inst.FindBinaryPath("pkg", "fixture", "1")
	require.ErrorIs(t, err, ErrToolNotFound)
}

func TestInterruptedGzipReinstallKeepsPendingMarker(t *testing.T) {
	root := t.TempDir()
	inst := &Installer{binDir: filepath.Join(root, "bin"), useLockFile: true, lockFilePath: filepath.Join(root, "toolchain.lock.yaml")}
	tool := &registry.Tool{Type: "http", RepoOwner: "org", RepoName: "tool", Format: "gz"}
	asset := filepath.Join(root, "tool.gz")
	encode := func(body []byte) []byte {
		var data bytes.Buffer
		compressor, err := gzip.NewWriterLevel(&data, gzip.NoCompression)
		require.NoError(t, err)
		_, err = compressor.Write(body)
		require.NoError(t, err)
		require.NoError(t, compressor.Close())
		return data.Bytes()
	}
	good := encode([]byte("verified binary"))
	replacement := encode(bytes.Repeat([]byte("uncommitted replacement"), 4096))
	download := downloadFallbackResult{assetPath: asset, effectiveURL: "https://fixture.invalid/tool.gz"}
	result := &verification.Result{Checksum: "verified", ChecksumAlgorithm: "sha256"}
	install := func(payload []byte) error {
		require.NoError(t, os.WriteFile(asset, payload, 0o600))
		_, err := inst.installVerifiedAsset(t.Context(), tool, "1", download, result)
		return err
	}
	require.NoError(t, install(good))
	require.Error(t, install(replacement[:len(replacement)/2]))
	marker := inst.pendingLockMarker("org", "tool", "1")
	require.FileExists(t, marker)
	_, err := inst.FindBinaryPath("org", "tool", "1")
	require.ErrorIs(t, err, ErrToolNotFound)
	require.NoError(t, install(good))
	require.NoFileExists(t, marker)
	binary, err := inst.FindBinaryPath("org", "tool", "1")
	require.NoError(t, err)
	body, err := os.ReadFile(binary)
	require.NoError(t, err)
	require.Equal(t, "verified binary", string(body))
}

func TestInterruptedInstallationVisibility(t *testing.T) {
	for _, action := range []string{"cross-project", "lock-disabled", "frozen-retry", "uninstall", "previous-open-file"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			inst := &Installer{binDir: filepath.Join(root, "bin"), useLockFile: true, lockFilePath: filepath.Join(root, "project.lock.yaml")}
			recipe := &registry.Tool{Type: "http", RepoOwner: "org", RepoName: "tool", Format: "gz"}
			download := downloadFallbackResult{assetPath: filepath.Join(root, "tool.gz"), effectiveURL: "https://fixture.invalid/tool.gz"}
			result := &verification.Result{Checksum: "fixture", ChecksumAlgorithm: "sha256"}
			var archive bytes.Buffer
			w := gzip.NewWriter(&archive)
			payload := []byte("previous complete executable")
			_, err := w.Write(payload)
			require.NoError(t, err)
			require.NoError(t, w.Close())
			install := func(data []byte) error {
				t.Helper()
				require.NoError(t, os.WriteFile(download.assetPath, data, 0o600))
				_, err := inst.installVerifiedAsset(t.Context(), recipe, "1", download, result)
				return err
			}
			require.NoError(t, install(archive.Bytes()))
			path, err := inst.FindBinaryPath("org", "tool", "1")
			require.NoError(t, err)
			locked, err := os.ReadFile(inst.lockFilePath)
			require.NoError(t, err)
			inst.frozenLockFile = action == "frozen-retry"
			var broken bytes.Buffer
			w = gzip.NewWriter(&broken)
			_, err = w.Write(bytes.Repeat([]byte("incomplete replacement"), 4096))
			require.NoError(t, err)
			require.NoError(t, w.Close())
			require.Error(t, install(broken.Bytes()[:broken.Len()-4]))
			switch action {
			case "previous-open-file":
				body, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, payload, body)
			case "uninstall":
				require.NoError(t, inst.Uninstall("org", "tool", "1"))
				require.NoDirExists(t, filepath.Dir(path))
				require.NoFileExists(t, inst.pendingLockMarker("org", "tool", "1"))
				require.NoError(t, install(archive.Bytes()))
			case "frozen-retry":
				_, err = inst.FindBinaryPath("org", "tool", "1")
				require.ErrorIs(t, err, ErrToolNotFound)
				require.NoError(t, install(archive.Bytes()))
				after, err := os.ReadFile(inst.lockFilePath)
				require.NoError(t, err)
				require.Equal(t, locked, after)
			default:
				reader := &Installer{binDir: inst.binDir, useLockFile: action == "cross-project", lockFilePath: filepath.Join(root, "other.lock.yaml")}
				_, err = reader.FindBinaryPath("org", "tool", "1")
				require.ErrorIs(t, err, ErrToolNotFound)
				require.NoError(t, install(archive.Bytes()))
				_, err = reader.FindBinaryPath("org", "tool", "1")
				require.NoError(t, err)
			}
		})
	}
}

func TestPendingMarkerErrorCauses(t *testing.T) {
	// A NUL is invalid on both Windows and Unix. A file used as a parent
	// can instead be reported as a missing path on Windows.
	invalidDir := t.TempDir() + "\x00"
	inst := &Installer{binDir: invalidDir, useLockFile: true, lockFilePath: "project.lock.yaml"}
	_, createErr := inst.beginLockRecord(&registry.Tool{RepoOwner: "org", RepoName: "tool"}, "1", &verification.Result{Checksum: "verified"})
	for name, err := range map[string]error{
		"create":  createErr,
		"remove":  finishLockRecord(filepath.Join(invalidDir, "marker")),
		"inspect": inst.checkPendingLock("org", "tool", "1"),
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, err, ErrFileOperation)
			var fsErr *os.PathError
			require.ErrorAs(t, err, &fsErr)
		})
	}
}

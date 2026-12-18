package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	lf := New()

	assert.NotNil(t, lf)
	assert.Equal(t, 1, lf.Version)
	assert.NotNil(t, lf.Tools)
	assert.Equal(t, currentLockFileVersion, lf.Metadata.LockFileVersion)
	assert.NotEmpty(t, lf.Metadata.GeneratedAt)
	assert.NotEmpty(t, lf.Metadata.AtmosVersion)

	// Verify GeneratedAt is valid RFC3339
	_, err := time.Parse(time.RFC3339, lf.Metadata.GeneratedAt)
	assert.NoError(t, err)
}

func TestSave_And_Load(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "test.lock.yaml")

	// Create a lock file
	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	versionEntry := tool.GetOrCreateVersion("1.13.4")
	versionEntry.BinaryName = "terraform"
	versionEntry.Source = "https://github.com/aquaproj/aqua-registry"

	platform := &PlatformEntry{
		URL:      "https://example.com/terraform.zip",
		Checksum: "sha256:abc123def456",
		Size:     95842304,
	}
	versionEntry.Platforms["darwin_arm64"] = platform

	// Save
	err := Save(tmpFile, lf)
	require.NoError(t, err)

	// Verify file exists
	_, err = os.Stat(tmpFile)
	assert.NoError(t, err)

	// Read file contents
	content, err := os.ReadFile(tmpFile)
	require.NoError(t, err)

	// The lockfile preamble identifies the file, recommends committing it, and tells
	// users how to regenerate. See `lockFileHeader` in lockfile.go.
	assert.Contains(t, string(content), "# toolchain.lock.yaml — programmatically managed by Atmos.")
	assert.Contains(t, string(content), "RECOMMENDATION: commit this file to version control")
	assert.Contains(t, string(content), "atmos toolchain lock")

	// Verify content
	assert.Contains(t, string(content), "hashicorp/terraform")
	assert.Contains(t, string(content), "1.13.4")
	assert.Contains(t, string(content), "sha256:abc123def456")

	// Verify the repo's 2-space YAML indent standard, not yaml.v3's bare-Marshal 4-space
	// default: "tools:" -> "  hashicorp/terraform:" -> "    versions:" is 2-space-per-level.
	assert.Contains(t, string(content), "\n  hashicorp/terraform:\n")
	assert.Contains(t, string(content), "\n    versions:\n")
	assert.NotContains(t, string(content), "\n    hashicorp/terraform:\n")
	assert.NotContains(t, string(content), "\n        versions:\n")

	// Load back
	loaded, err := Load(tmpFile)
	require.NoError(t, err)

	assert.Equal(t, 1, loaded.Version)
	assert.Len(t, loaded.Tools, 1)

	loadedTool := loaded.Tools["hashicorp/terraform"]
	require.NotNil(t, loadedTool)
	loadedVersion := loadedTool.Versions["1.13.4"]
	require.NotNil(t, loadedVersion)
	assert.Equal(t, "terraform", loadedVersion.BinaryName)
	assert.Equal(t, "https://github.com/aquaproj/aqua-registry", loadedVersion.Source)

	loadedPlatform := loadedVersion.Platforms["darwin_arm64"]
	require.NotNil(t, loadedPlatform)
	assert.Equal(t, "https://example.com/terraform.zip", loadedPlatform.URL)
	assert.Equal(t, "sha256:abc123def456", loadedPlatform.Checksum)
	assert.Equal(t, int64(95842304), loadedPlatform.Size)
}

func TestSave_CreatesDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "subdir", "nested", "test.lock.yaml")

	lf := New()
	err := Save(tmpFile, lf)
	require.NoError(t, err)

	// Verify file and directories were created
	_, err = os.Stat(tmpFile)
	assert.NoError(t, err)
}

func TestSave_NilLockFile(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "test.lock.yaml")

	err := Save(tmpFile, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockFileNil))
}

func TestSave_UpdatesMetadata(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "test.lock.yaml")

	lf := New()

	// Save once
	err := Save(tmpFile, lf)
	require.NoError(t, err)

	// Load back
	loaded, err := Load(tmpFile)
	require.NoError(t, err)
	firstTime := loaded.Metadata.GeneratedAt

	// Wait to ensure time difference (RFC3339 is second-precision)
	time.Sleep(1100 * time.Millisecond)

	// Save again
	err = Save(tmpFile, loaded)
	require.NoError(t, err)

	// Load again and verify metadata was updated
	reloaded, err := Load(tmpFile)
	require.NoError(t, err)

	// GeneratedAt should be updated on second save
	assert.NotEqual(t, firstTime, reloaded.Metadata.GeneratedAt)
}

func TestLoad_FileNotFound(t *testing.T) {
	tmpDir := t.TempDir()
	nonExistentFile := filepath.Join(tmpDir, "does-not-exist.yaml")

	_, err := Load(nonExistentFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read lock file")
}

func TestLoad_InvalidYAML(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "invalid.yaml")

	// Write invalid YAML
	err := os.WriteFile(tmpFile, []byte("invalid: yaml: content: {{{"), 0o644)
	require.NoError(t, err)

	_, err = Load(tmpFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse lock file")
}

func TestLoad_MissingVersion(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "missing-version.yaml")

	// Write lock file without top-level version
	content := `tools:
  terraform:
    versions:
      1.13.4: {}
metadata:
  generated_at: "2025-01-01T00:00:00Z"
`
	err := os.WriteFile(tmpFile, []byte(content), 0o644)
	require.NoError(t, err)

	_, err = Load(tmpFile)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidLockFile))
}

// TestLoad_MigratesLegacyV1ToolShape reproduces a real-world upgrade bug: every released
// version through v1.226.0-rc.4 wrote toolchain.lock.yaml with "version"/"platforms" directly
// on the tool (lock_file_version: 1). Unmarshaling that shape into the current (v2) Tool struct
// -- which nests that data under a "versions" map, to support locking more than one version of
// the same tool -- silently leaves Versions nil for every tool, since the v1 keys don't match
// any v2 field. That would make Verify report every tool as missing its version and force
// install to silently re-lock everything, defeating the supply-chain guarantee use_lock_file
// exists to provide. Load must recover the v1 data instead of dropping it.
func TestLoad_MigratesLegacyV1ToolShape(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "v1.lock.yaml")

	// The exact v1 on-disk shape (verified against the real v1.226.0-rc.4 release).
	content := `version: 1
tools:
  hashicorp/terraform:
    version: "1.11.4"
    source: https://github.com/aquaproj/aqua-registry
    binary_name: terraform
    installed_at: "2025-01-01T00:00:00Z"
    platforms:
      darwin_arm64:
        url: https://example.com/terraform.zip
        checksum: sha256:deadbeef
        checksum_algorithm: sha256
        size: 12345
metadata:
  generated_at: "2025-01-01T00:00:00Z"
  atmos_version: "1.200.0"
  platform: darwin_arm64
  lock_file_version: 1
`
	require.NoError(t, os.WriteFile(tmpFile, []byte(content), 0o644))

	loaded, err := Load(tmpFile)
	require.NoError(t, err)

	tool := loaded.Tools["hashicorp/terraform"]
	require.NotNil(t, tool, "expected the legacy tool entry to survive migration")
	require.Contains(t, tool.Versions, "1.11.4", "the v1 version must be recovered, not dropped")

	entry := tool.Versions["1.11.4"]
	assert.Equal(t, "https://github.com/aquaproj/aqua-registry", entry.Source)
	assert.Equal(t, "terraform", entry.BinaryName)
	assert.Equal(t, "2025-01-01T00:00:00Z", entry.InstalledAt)
	require.Contains(t, entry.Platforms, "darwin_arm64")
	assert.Equal(t, "sha256:deadbeef", entry.Platforms["darwin_arm64"].Checksum)
	assert.Equal(t, "sha256", entry.Platforms["darwin_arm64"].ChecksumAlgorithm)
	assert.Equal(t, int64(12345), entry.Platforms["darwin_arm64"].Size)

	assert.Equal(t, currentLockFileVersion, loaded.Metadata.LockFileVersion,
		"a migrated file must be stamped with the current version so re-saving it persists v2 shape")

	// Verify must succeed post-migration -- this is the actual user-facing contract broken by
	// the bug: a stale lockFileVersion previously meant Verify (and thus install's
	// checksum-mismatch guard) treated every tool as missing its version.
	require.NoError(t, Verify(tmpFile))
}

func TestGetOrCreateTool_CreateNew(t *testing.T) {
	lf := New()

	tool := lf.GetOrCreateTool("hashicorp/terraform")

	assert.NotNil(t, tool)
	assert.NotNil(t, tool.Versions)
	assert.Empty(t, tool.Versions)

	// Verify it was added to the lock file
	assert.Len(t, lf.Tools, 1)
	assert.Equal(t, tool, lf.Tools["hashicorp/terraform"])
}

func TestGetOrCreateTool_GetExisting(t *testing.T) {
	lf := New()

	// Create first
	tool1 := lf.GetOrCreateTool("hashicorp/terraform")
	version1 := tool1.GetOrCreateVersion("1.13.4")
	originalInstalledAt := version1.InstalledAt

	// Get existing
	tool2 := lf.GetOrCreateTool("hashicorp/terraform")

	// Should return same instance
	assert.Equal(t, tool1, tool2)
	version2 := tool2.Versions["1.13.4"]
	require.NotNil(t, version2)
	assert.Equal(t, originalInstalledAt, version2.InstalledAt)

	// Should still have only one tool
	assert.Len(t, lf.Tools, 1)
}

func TestGetOrCreateVersion_GetExisting(t *testing.T) {
	tool := &Tool{}

	v1 := tool.GetOrCreateVersion("1.13.4")
	v1.BinaryName = "terraform"

	v2 := tool.GetOrCreateVersion("1.13.4")

	assert.Same(t, v1, v2)
	assert.Equal(t, "terraform", v2.BinaryName)
	assert.Len(t, tool.Versions, 1)
}

// TestGetOrCreateTool_ExistingWithNilVersions covers loading a legacy v1
// lockfile: the old flat Version/Platforms format never populated a
// "versions" YAML key, so unmarshaling it into the v2 Tool struct leaves
// Versions nil even though the tool entry itself exists. GetOrCreateTool must
// heal that nil map in place rather than panicking the first time a caller
// (e.g. AddTool locking a new version) tries to write into it.
func TestGetOrCreateTool_ExistingWithNilVersions(t *testing.T) {
	lf := New()
	existing := &Tool{Versions: nil}
	lf.Tools["hashicorp/terraform"] = existing

	tool := lf.GetOrCreateTool("hashicorp/terraform")

	assert.Same(t, existing, tool, "must heal the existing entry in place, not replace it")
	assert.NotNil(t, tool.Versions)
	assert.Empty(t, tool.Versions)

	// Confirm the healed map is actually writable.
	version := tool.GetOrCreateVersion("1.13.4")
	assert.NotNil(t, version)
	assert.Len(t, tool.Versions, 1)
}

// TestGetOrCreateVersion_ExistingWithNilPlatforms covers a version entry
// that exists (e.g. read back from a hand-edited or partially-written
// lockfile) but has no "platforms" key, leaving Platforms nil.
// GetOrCreateVersion must heal that nil map in place rather than panicking
// the first time a caller writes a platform entry into it.
func TestGetOrCreateVersion_ExistingWithNilPlatforms(t *testing.T) {
	tool := &Tool{Versions: map[string]*VersionEntry{
		"1.13.4": {Platforms: nil, BinaryName: "terraform"},
	}}
	existing := tool.Versions["1.13.4"]

	version := tool.GetOrCreateVersion("1.13.4")

	assert.Same(t, existing, version, "must heal the existing entry in place, not replace it")
	assert.Equal(t, "terraform", version.BinaryName, "healing Platforms must not disturb other fields")
	assert.NotNil(t, version.Platforms)
	assert.Empty(t, version.Platforms)

	// Confirm the healed map is actually writable.
	version.Platforms["darwin_arm64"] = &PlatformEntry{URL: "https://example.com/terraform"}
	assert.Len(t, tool.Versions["1.13.4"].Platforms, 1)
}

func TestTool_MultipleVersions(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "multi-version.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("mikefarah/yq")

	v1 := tool.GetOrCreateVersion("4.45.1")
	v1.Platforms["darwin_arm64"] = &PlatformEntry{URL: "https://example.com/yq-4.45.1", Checksum: "sha256:v1"}

	v2 := tool.GetOrCreateVersion("4.50.1")
	v2.Platforms["darwin_arm64"] = &PlatformEntry{URL: "https://example.com/yq-4.50.1", Checksum: "sha256:v2"}

	require.NoError(t, Save(tmpFile, lf))

	loaded, err := Load(tmpFile)
	require.NoError(t, err)

	loadedTool := loaded.Tools["mikefarah/yq"]
	require.NotNil(t, loadedTool)
	require.Len(t, loadedTool.Versions, 2, "locking a second version of the same tool must not discard the first")
	assert.Equal(t, "sha256:v1", loadedTool.Versions["4.45.1"].Platforms["darwin_arm64"].Checksum)
	assert.Equal(t, "sha256:v2", loadedTool.Versions["4.50.1"].Platforms["darwin_arm64"].Checksum)
}

func TestGetOrCreateTool_NilTools(t *testing.T) {
	lf := &LockFile{
		Version: 1,
		Tools:   nil, // Explicitly nil
	}

	tool := lf.GetOrCreateTool("hashicorp/terraform")

	assert.NotNil(t, tool)
	assert.NotNil(t, lf.Tools)
	assert.Len(t, lf.Tools, 1)
}

func TestRemoveTool(t *testing.T) {
	lf := New()

	// Add multiple tools
	tool1 := lf.GetOrCreateTool("hashicorp/terraform")
	tool1.GetOrCreateVersion("1.13.4")

	tool2 := lf.GetOrCreateTool("kubernetes/kubectl")
	tool2.GetOrCreateVersion("1.34.1")

	assert.Len(t, lf.Tools, 2)

	// Remove one
	lf.RemoveTool("hashicorp/terraform")

	assert.Len(t, lf.Tools, 1)
	assert.Nil(t, lf.Tools["hashicorp/terraform"])
	assert.NotNil(t, lf.Tools["kubernetes/kubectl"])
}

func TestRemoveTool_NonExistent(t *testing.T) {
	lf := New()

	tool := lf.GetOrCreateTool("hashicorp/terraform")
	tool.GetOrCreateVersion("1.13.4")

	// Remove non-existent tool (should not error)
	lf.RemoveTool("does-not-exist")

	// Original tool should still be there
	assert.Len(t, lf.Tools, 1)
	assert.NotNil(t, lf.Tools["hashicorp/terraform"])
}

func TestRemoveVersion(t *testing.T) {
	tool := &Tool{}
	tool.GetOrCreateVersion("4.45.1")
	tool.GetOrCreateVersion("4.50.1")
	require.Len(t, tool.Versions, 2)

	tool.RemoveVersion("4.45.1")

	assert.Len(t, tool.Versions, 1)
	assert.NotNil(t, tool.Versions["4.50.1"])
}

func TestVerify_ValidLockFile(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "valid.lock.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	version := tool.GetOrCreateVersion("1.13.4")
	version.Platforms["darwin_arm64"] = &PlatformEntry{
		URL:      "https://example.com/terraform.zip",
		Checksum: "sha256:abc123",
		Size:     123456,
	}

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	assert.NoError(t, err)
}

func TestVerify_InvalidVersion(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "invalid-version.yaml")

	content := `version: 0
tools:
  terraform:
    versions:
      1.13.4: {}
metadata:
  generated_at: "2025-01-01T00:00:00Z"
  lock_file_version: 1
`
	err := os.WriteFile(tmpFile, []byte(content), 0o644)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidLockFile))
}

func TestVerify_InvalidMetadataVersion(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "invalid-metadata.yaml")

	content := `version: 1
tools:
  terraform:
    versions:
      1.13.4:
        platforms:
          darwin_arm64:
            url: "https://example.com/terraform.zip"
            checksum: "sha256:abc123"
metadata:
  generated_at: "2025-01-01T00:00:00Z"
  lock_file_version: 0
`
	err := os.WriteFile(tmpFile, []byte(content), 0o644)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrInvalidLockFile))
}

func TestVerify_MissingToolVersion(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "missing-tool-version.yaml")

	lf := New()
	lf.GetOrCreateTool("hashicorp/terraform") // No version added.

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrToolMissingVersion))
}

func TestVerify_NoPlatforms(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "no-platforms.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	tool.GetOrCreateVersion("1.13.4")
	// No platforms added.

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrToolNoPlatforms))
}

func TestVerify_MissingPlatformURL(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "missing-url.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	version := tool.GetOrCreateVersion("1.13.4")
	version.Platforms["darwin_arm64"] = &PlatformEntry{
		URL:      "", // Missing URL
		Checksum: "sha256:abc123",
	}

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrPlatformNoURL))
}

func TestVerify_MissingPlatformChecksum(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "missing-checksum.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	version := tool.GetOrCreateVersion("1.13.4")
	version.Platforms["darwin_arm64"] = &PlatformEntry{
		URL:      "https://example.com/terraform.zip",
		Checksum: "", // Missing checksum
	}

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrPlatformNoChecksum))
}

func TestVerify_NilPlatformEntry(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "nil-platform.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	version := tool.GetOrCreateVersion("1.13.4")
	version.Platforms["darwin_arm64"] = nil // Nil platform entry

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrPlatformEntryNil)
	assert.Contains(t, err.Error(), "hashicorp/terraform/darwin_arm64")
}

func TestVerify_NilVersionEntry(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "nil-version.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	tool.Versions["1.13.4"] = nil // Nil version entry

	err := Save(tmpFile, lf)
	require.NoError(t, err)

	err = Verify(tmpFile)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrVersionEntryNil)
	assert.Contains(t, err.Error(), "hashicorp/terraform@1.13.4")
}

func TestVerify_FileNotFound(t *testing.T) {
	tmpDir := t.TempDir()
	nonExistentFile := filepath.Join(tmpDir, "does-not-exist.yaml")

	err := Verify(nonExistentFile)
	require.Error(t, err)
}

func TestLockFile_MultiplePlatforms(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "multi-platform.yaml")

	lf := New()
	tool := lf.GetOrCreateTool("hashicorp/terraform")
	version := tool.GetOrCreateVersion("1.13.4")
	version.BinaryName = "terraform"

	// Add multiple platforms
	platforms := map[string]*PlatformEntry{
		"darwin_arm64": {
			URL:      "https://example.com/terraform-darwin-arm64.zip",
			Checksum: "sha256:darwin_arm64_checksum",
			Size:     95842304,
		},
		"darwin_amd64": {
			URL:      "https://example.com/terraform-darwin-amd64.zip",
			Checksum: "sha256:darwin_amd64_checksum",
			Size:     98765432,
		},
		"linux_amd64": {
			URL:      "https://example.com/terraform-linux-amd64.zip",
			Checksum: "sha256:linux_amd64_checksum",
			Size:     87654321,
		},
		"windows_amd64": {
			URL:      "https://example.com/terraform-windows-amd64.zip",
			Checksum: "sha256:windows_amd64_checksum",
			Size:     99123456,
		},
	}

	for platform, entry := range platforms {
		version.Platforms[platform] = entry
	}

	// Save and load
	err := Save(tmpFile, lf)
	require.NoError(t, err)

	loaded, err := Load(tmpFile)
	require.NoError(t, err)

	loadedTool := loaded.Tools["hashicorp/terraform"]
	require.NotNil(t, loadedTool)
	loadedVersion := loadedTool.Versions["1.13.4"]
	require.NotNil(t, loadedVersion)
	assert.Len(t, loadedVersion.Platforms, 4)

	// Verify each platform
	for platform, expectedEntry := range platforms {
		actualEntry := loadedVersion.Platforms[platform]
		require.NotNil(t, actualEntry, "platform %s should exist", platform)
		assert.Equal(t, expectedEntry.URL, actualEntry.URL)
		assert.Equal(t, expectedEntry.Checksum, actualEntry.Checksum)
		assert.Equal(t, expectedEntry.Size, actualEntry.Size)
	}
}

func TestLockFile_MultipleTools(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "multi-tools.yaml")

	lf := New()

	// Add terraform
	tf := lf.GetOrCreateTool("hashicorp/terraform")
	tfVersion := tf.GetOrCreateVersion("1.13.4")
	tfVersion.Platforms["darwin_arm64"] = &PlatformEntry{
		URL:      "https://example.com/terraform.zip",
		Checksum: "sha256:terraform_checksum",
		Size:     95842304,
	}

	// Add kubectl
	kubectl := lf.GetOrCreateTool("kubernetes/kubectl")
	kubectlVersion := kubectl.GetOrCreateVersion("1.34.1")
	kubectlVersion.Platforms["darwin_arm64"] = &PlatformEntry{
		URL:      "https://example.com/kubectl",
		Checksum: "sha256:kubectl_checksum",
		Size:     45678901,
	}

	// Add opentofu
	tofu := lf.GetOrCreateTool("opentofu/opentofu")
	tofuVersion := tofu.GetOrCreateVersion("1.10.6")
	tofuVersion.Platforms["darwin_arm64"] = &PlatformEntry{
		URL:      "https://example.com/tofu.zip",
		Checksum: "sha256:tofu_checksum",
		Size:     89123456,
	}

	// Save and load
	err := Save(tmpFile, lf)
	require.NoError(t, err)

	loaded, err := Load(tmpFile)
	require.NoError(t, err)

	assert.Len(t, loaded.Tools, 3)
	assert.NotNil(t, loaded.Tools["hashicorp/terraform"])
	assert.NotNil(t, loaded.Tools["kubernetes/kubectl"])
	assert.NotNil(t, loaded.Tools["opentofu/opentofu"])

	assert.Contains(t, loaded.Tools["hashicorp/terraform"].Versions, "1.13.4")
	assert.Contains(t, loaded.Tools["kubernetes/kubectl"].Versions, "1.34.1")
	assert.Contains(t, loaded.Tools["opentofu/opentofu"].Versions, "1.10.6")
}

func TestLockfileSaveReplacesCompleteSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "toolchain.lock.yaml")
	prior := New()
	prior.Tools["org/tool"] = &Tool{Versions: map[string]*VersionEntry{"1": {}}}
	require.NoError(t, Save(path, prior))
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	link := path + ".snapshot"
	require.NoError(t, os.Link(path, link))
	next := New()
	require.NoError(t, Save(path, next))
	retained, err := os.ReadFile(link)
	require.NoError(t, err)
	require.Equal(t, string(original), string(retained))
	restored, err := Load(path)
	require.NoError(t, err)
	require.Empty(t, restored.Tools)
}

func TestLockfileSaveFallsBackWhenReplacementIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires an unprivileged process and POSIX directory permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "toolchain.lock.yaml")
	require.NoError(t, Save(path, New()))
	before, err := os.Stat(path)
	require.NoError(t, err)
	// The file stays writable, but creating a replacement beside it is forbidden.
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) })
	next := New()
	next.GetOrCreateTool("org/tool").GetOrCreateVersion("1").BinaryName = "demo"
	require.NoError(t, Save(path, next))
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, os.SameFile(before, after))
	loaded, err := Load(path)
	require.NoError(t, err)
	require.Equal(t, "demo", loaded.Tools["org/tool"].Versions["1"].BinaryName)
}

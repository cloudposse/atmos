package configuration

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	"github.com/cloudposse/atmos/internal/privatefile"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestSensitiveGeneratedFileWindowsACLBeforeWrite(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "overwrite"}[existing], func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "secret.tf")
			previous := []byte("old content remains until access is restricted")
			if existing {
				require.NoError(t, os.WriteFile(path, previous, 0o644))
				// Explicit Everyone read access must be removed on overwrite.
				security, err := windows.SecurityDescriptorFromString("D:(A;;FA;;;OW)(A;;GR;;;WD)")
				require.NoError(t, err)
				dacl, _, err := security.DACL()
				require.NoError(t, err)
				require.NoError(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
					windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil))
			}
			root, err := os.OpenRoot(directory)
			require.NoError(t, err)
			defer root.Close()
			file := schema.ComponentConfigurationFile{Path: "secret.tf", IfExists: "overwrite", Sensitive: true, Content: []byte("new")}
			output, err := openGeneratedFile(root, file, existing)
			require.NoError(t, err)
			t.Cleanup(func() { _ = output.Close() })
			require.NoError(t, privatefile.Verify(output))
			info, err := output.Stat()
			require.NoError(t, err)
			if existing {
				require.EqualValues(t, len(previous), info.Size(), "opening must not truncate before ACL restriction")
			} else {
				require.Zero(t, info.Size())
			}
			reader, err := os.Open(path)
			if reader != nil {
				_ = reader.Close()
			}
			require.ErrorIs(t, err, windows.ERROR_SHARING_VIOLATION)
			require.NoError(t, output.Close())
			require.NoError(t, WriteFiles(directory, []schema.ComponentConfigurationFile{file}))
			content, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, file.Content, content)
			reader, err = os.Open(path)
			require.NoError(t, err)
			defer reader.Close()
			require.NoError(t, privatefile.Verify(reader))
		})
	}
}

func TestSensitiveGeneratedFileWindowsExistingReader(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "secret.tf")
	previous := []byte("original")
	require.NoError(t, os.WriteFile(path, previous, 0o644))
	reader, err := os.Open(path)
	require.NoError(t, err)
	defer reader.Close()
	err = WriteFiles(directory, []schema.ComponentConfigurationFile{{Path: "secret.tf", IfExists: "overwrite", Sensitive: true, Content: []byte("secret")}})
	// Replacing a file another process holds open fails: the temporary file cannot be renamed over
	// it. Windows reports that as a sharing violation or as access denied depending on the handle.
	require.Error(t, err)
	require.True(t, errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED), "unexpected error: %v", err)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, previous, content)
}

// A sensitive file is replaced through a temporary file renamed over it, which replaces the
// directory entry and never writes through a hard link, so the other name keeps its bytes.
func TestSensitiveGeneratedFileWindowsReplacementLeavesHardLinkUntouched(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "original.tf")
	previous := []byte("original")
	require.NoError(t, os.WriteFile(path, previous, 0o644))
	require.NoError(t, os.Link(path, filepath.Join(directory, "secret.tf")))
	require.NoError(t, WriteFiles(directory, []schema.ComponentConfigurationFile{{Path: "secret.tf", IfExists: "overwrite", Sensitive: true, Content: []byte("secret")}}))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, previous, content, "the other hard link must not be written through")
	replaced, err := os.ReadFile(filepath.Join(directory, "secret.tf"))
	require.NoError(t, err)
	require.Equal(t, []byte("secret"), replaced)
}

func TestSensitiveGeneratedFileWindowsRejectsReparsePoint(t *testing.T) {
	directory := t.TempDir()
	outside := filepath.Join(t.TempDir(), "original.tf")
	previous := []byte("original")
	require.NoError(t, os.WriteFile(outside, previous, 0o644))
	if err := os.Symlink(outside, filepath.Join(directory, "secret.tf")); err != nil {
		t.Skipf("symlink creation requires Windows developer mode or privilege: %v", err)
	}
	require.Error(t, WriteFiles(directory, []schema.ComponentConfigurationFile{{Path: "secret.tf", IfExists: "overwrite", Sensitive: true, Content: []byte("secret")}}))
	content, err := os.ReadFile(outside)
	require.NoError(t, err)
	require.Equal(t, previous, content)
}

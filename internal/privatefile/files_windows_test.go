package privatefile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestSensitiveGeneratedFileWindowsACLFailurePreservesContent(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "secret.tf")
	previous := []byte("original")
	require.NoError(t, os.WriteFile(path, previous, 0o644))
	// A read-only handle cannot set the DACL. Exercise the real Windows failure.
	reader, err := os.Open(path)
	require.NoError(t, err)
	defer reader.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	require.NoError(t, err)
	security, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	require.NoError(t, err)
	require.Error(t, restrictGeneratedFile(windows.Handle(reader.Fd()), user.User.Sid, security))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, previous, content)
}

func TestSensitiveGeneratedFileWindowsRejectsDifferentOwner(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "secret.tf")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0o644))
	reader, err := os.Open(path)
	require.NoError(t, err)
	defer reader.Close()
	other, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	require.NoError(t, err)
	require.ErrorContains(t, validateSensitiveGeneratedFile(windows.Handle(reader.Fd()), other), "owned by the current user")
}

func TestSensitiveGeneratedFileWindowsACLVerification(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	require.NoError(t, err)
	entry := "(A;;FA;;;" + user.User.Sid.String() + ")"
	expected, err := windows.SecurityDescriptorFromString("D:P" + entry)
	require.NoError(t, err)
	dacl, _, err := expected.DACL()
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		sddl  string
		valid bool
	}{
		{"protected", "D:P" + entry, true},
		{"auto-inheritance-history", "D:PAI" + entry, true},
		{"unprotected", "D:" + entry, false},
		{"everyone", "D:P(A;;FA;;;WD)", false},
		{"extra-reader", "D:P" + entry + "(A;;GR;;;WD)", false},
		{"empty", "D:P", false},
		{"null", "D:NO_ACCESS_CONTROL", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			actual, err := windows.SecurityDescriptorFromString(tc.sddl)
			require.NoError(t, err)
			err = verifyGeneratedFileACL(actual, user.User.Sid, dacl)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

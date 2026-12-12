package oci_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	// The fakeHelperPrefix is the executable name prefix that makes the test binary act as a Docker
	// credential helper instead of running tests.
	fakeHelperPrefix = "docker-credential-atmostest"
	// The fakeHelperMarkerEnv is the variable the fake helper reports back in the username.
	fakeHelperMarkerEnv = "ATMOS_TEST_MARKER"
	// The fakeHelperNotFound is the marker value that makes the fake helper report "not found".
	fakeHelperNotFound = "none"
)

// sharedHelperDir holds the fake credential helper executables for the whole test process. It is
// set by TestMain, outside any per-test directory.
var sharedHelperDir string

// TestMain lets the test binary double as a cross-platform Docker credential helper: a copy of it
// named docker-credential-atmostest* answers the credential-helper protocol, and any other name
// runs the tests.
//
// The helper copies live in one directory created here rather than in t.TempDir(). On Windows a
// freshly executed .exe can stay locked for a moment after its process exits (antivirus scans,
// handle release), so deleting it during t.TempDir() cleanup fails with "Access is denied", and a
// failed t.TempDir() cleanup fails the test. Removing the directory here is best effort and its
// error is ignored.
func TestMain(m *testing.M) {
	exe := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if strings.HasPrefix(exe, fakeHelperPrefix) {
		os.Exit(runFakeCredentialHelper(exe))
	}
	dir, err := installFakeHelpers()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot install fake credential helpers:", err)
		os.Exit(1)
	}
	sharedHelperDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// installFakeHelpers copies the test binary to a new directory under the OS temp directory, once
// per helper name. It never hard-links: a link to the running test binary cannot be deleted on
// Windows while the test process is alive.
func installFakeHelpers() (string, error) {
	dir, err := os.MkdirTemp("", "atmos-oci-helpers-") //nolint:lintroller // TestMain has no *testing.T; removed after the run.
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	for _, suffix := range []string{"", "-b"} {
		if err := copyExecutable(exe, filepath.Join(dir, fakeHelperPrefix+suffix+ext)); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// runFakeCredentialHelper implements the "get" action. The username carries the helper name and
// the marker variable the helper process saw, so tests can tell which environment it started with.
func runFakeCredentialHelper(name string) int {
	if len(os.Args) < 2 || os.Args[1] != "get" {
		fmt.Fprintln(os.Stderr, "unsupported action")
		return 1
	}
	server, _ := io.ReadAll(os.Stdin)
	marker := os.Getenv(fakeHelperMarkerEnv)
	if marker == fakeHelperNotFound {
		fmt.Fprintln(os.Stdout, "credentials not found in native keychain")
		return 1
	}
	fmt.Fprintf(os.Stdout, `{"ServerURL":%q,"Username":%q,"Secret":%q}`, strings.TrimSpace(string(server)), name+":"+marker, "secret:"+marker)
	return 0
}

// fakeHelperPath returns the shared directory holding copies of the test binary named like Docker
// credential helpers, one per suffix. It is created once in TestMain and shared by all tests.
func fakeHelperPath(t *testing.T) string {
	t.Helper()
	require.NotEmpty(t, sharedHelperDir, "TestMain did not install the fake credential helpers")
	return sharedHelperDir
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

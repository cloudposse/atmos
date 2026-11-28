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

// TestMain lets the test binary double as a cross-platform Docker credential helper: a copy of it
// named docker-credential-atmostest* answers the credential-helper protocol, and any other name
// runs the tests.
func TestMain(m *testing.M) {
	exe := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if strings.HasPrefix(exe, fakeHelperPrefix) {
		os.Exit(runFakeCredentialHelper(exe))
	}
	os.Exit(m.Run())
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

// fakeHelperPath returns a per-test directory holding copies of the test binary named like Docker
// credential helpers, one per suffix. It is removed with the test.
func fakeHelperPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	require.NoError(t, err)
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	for _, suffix := range []string{"", "-b"} {
		dst := filepath.Join(dir, fakeHelperPrefix+suffix+ext)
		// Prefer a hard link: the test binary can be large. Fall back to a copy across volumes.
		if os.Link(exe, dst) != nil {
			require.NoError(t, copyExecutable(exe, dst))
		}
	}
	return dir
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

package imports

import (
	"fmt"
	"io"
	"os"
	"testing"
)

// testEnvHoldLease, set to 1, makes the test binary act as another Atmos run that uses the current version
// of testSourceURI cached under its working directory. It prints the version directory and keeps using it
// until its stdin is closed.
const testEnvHoldLease = "_ATMOS_TEST_HOLD_LEASE"

func TestMain(m *testing.M) {
	if os.Getenv(testEnvHoldLease) == "1" {
		os.Exit(holdLeaseForTest())
	}
	os.Exit(m.Run())
}

func holdLeaseForTest() int {
	baseDir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	dir, _, err := newSourceVersions(baseDir, testSourceURI).acquireCurrent("1h")
	if err != nil || dir == "" {
		fmt.Fprintln(os.Stderr, "no current version to use:", err)
		return 1
	}
	fmt.Fprintln(os.Stdout, dir)
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

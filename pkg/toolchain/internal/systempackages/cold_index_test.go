package systempackages

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAptDistinguishesAbsentPackagesFromMissingIndexes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	fakeManager(t, dir, "apt-cache", `if [ "$#" -eq 1 ]; then
  echo "$POLICY"
  echo "$DIAGNOSTIC" >&2
else
  echo "N: Unable to locate package absent" >&2
fi`)
	const status = "Package files:\n 100 /var/lib/dpkg/status\n     release a=now\n"
	for _, tc := range []struct {
		name, policy, diagnostic string
		wantErr                  error
	}{
		{"cold", status + "Pinned packages:", "", ErrPackageIndexesMissing},
		{"warm", status + " 500 file:/local stable/main arm64 Packages\nPinned packages:", "", nil},
		{"missing metadata", "", "", errManagerMetadata},
		{"query failed", status + "Pinned packages:", "E: failed to read metadata", errManagerQuery},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("POLICY", tc.policy)
			t.Setenv("DIAGNOSTIC", tc.diagnostic)
			got, err := Inspect(t.Context(), "apt", "absent", "absent", "")
			require.ErrorIs(t, err, tc.wantErr)
			require.Empty(t, got)
			if errors.Is(tc.wantErr, ErrPackageIndexesMissing) {
				require.ErrorContains(t, err, "apt-get update")
			}
		})
	}
}

func TestApkColdCacheErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	fakeManager(t, dir, "apk", `if [ "$1" = policy ]; then
  echo "$POLICY"
  echo "$DIAGNOSTIC" >&2
  exit "$RC"
fi
echo "$OWNERSHIP_ERROR" >&2`)
	const missing = "WARNING: opening from cache https://example.org/main: No such file or directory"
	t.Setenv("POLICY", "jq policy:\n  1.7-r0:\n    lib/apk/db/installed")
	t.Setenv("RC", "0")
	t.Setenv("DIAGNOSTIC", missing)
	e, err := Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorIs(t, err, ErrPackageIndexesMissing)
	require.Equal(t, "1.7-r0", e.Installed)
	require.Empty(t, e.Candidate)

	t.Setenv("OWNERSHIP_ERROR", "WARNING: permission denied")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorIs(t, err, errManagerQuery)
	t.Setenv("OWNERSHIP_ERROR", "")
	t.Setenv("POLICY", "")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorIs(t, err, ErrPackageIndexesMissing)

	t.Setenv("DIAGNOSTIC", missing+"\nWARNING: invalid signature")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorIs(t, err, errManagerQuery)
	require.ErrorContains(t, err, "invalid signature")

	t.Setenv("DIAGNOSTIC", missing)
	t.Setenv("RC", "1")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorContains(t, err, "exit status 1")
	require.NotErrorIs(t, err, ErrPackageIndexesMissing)
}

func TestApkPolicyWithWarningsNeedsUsableMetadata(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	fakeManager(t, dir, "apk", `echo "$MESSAGE" >&2; echo "$POLICY"; exit "$RC"`)
	t.Setenv("MESSAGE", "WARNING: repository is read-only")
	t.Setenv("RC", "0")
	t.Setenv("POLICY", "jq policy:\n  1.7-r0:\n    https://mirror")
	e, err := Inspect(t.Context(), "apk", "jq", "jq", "")
	require.NoError(t, err)
	require.Equal(t, "1.7-r0", e.Candidate)
	for _, policy := range []string{"invalid metadata", "jq policy:\n    lib/apk/db/installed", "1.7-r0:", "jq policy:\n  corrupt:", "jq policy:\n  1.7-r0:\nunparsed"} {
		t.Setenv("POLICY", policy)
		_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
		require.ErrorIs(t, err, errManagerMetadata)
	}
	t.Setenv("POLICY", "jq policy:\n  1.7-r0:\n    lib/apk/db/installed")
	t.Setenv("MESSAGE", "WARNING: read-only\nERROR: corrupted database")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorContains(t, err, "corrupted database")
	t.Setenv("MESSAGE", "WARNING: read-only")
	t.Setenv("RC", "2")
	_, err = Inspect(t.Context(), "apk", "jq", "jq", "")
	require.ErrorContains(t, err, "exit status 2")
}

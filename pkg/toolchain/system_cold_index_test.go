package toolchain

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
)

func TestSystemInstalledApkWithColdIndexes(t *testing.T) {
	cfg, dir := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"apk"}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "apk"), []byte(`#!/bin/sh
case "$1" in
policy)
 echo "WARNING: opening from cache https://example.org/main: No such file or directory" >&2
 printf 'jq policy:\n  1.7-r0:\n    lib/apk/db/installed\n'
 ;;
info) echo "$ROOT/1.7/bin/jq";;
esac`), 0o700))

	for _, request := range []string{"present", "1.7-r0", ">=1.7 <2"} {
		s, err := ResolveInstalledSystem(t.Context(), cfg, "system:jq", request)
		require.NoError(t, err)
		require.True(t, s.Ready)
		require.Equal(t, "1.7-r0", s.Installed)
		require.Equal(t, filepath.Join(dir, "1.7", "bin", "jq"), s.Binary)
	}
	_, err := ResolveSystem(t.Context(), cfg, "system:jq", "2.0-r1", true)
	require.ErrorIs(t, err, systempackages.ErrPackageIndexesMissing)
	require.ErrorContains(t, err, "apk update")
}

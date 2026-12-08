package registry

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
	"github.com/stretchr/testify/require"
)

func TestSystemSearchFiltersAbsentAndFailedProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX manager fixture")
	}
	root := t.TempDir()
	t.Setenv("PATH", root)
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	t.Setenv("BREW_PREFIX", filepath.Join(root, "1.0"))
	require.NoError(t, os.Mkdir(filepath.Join(root, "1.0"), 0o700))
	brew := filepath.Join(root, "brew")
	require.NoError(t, os.WriteFile(brew, []byte(`#!/bin/sh
case "$1" in
info)
 for name; do :; done
 installed='[]'
 if [ "$name" = ready ]; then installed='[{"version":"1.0"}]'; fi
 printf '{"formulae":[{"versions":{"stable":"1.0"},"installed":%s}]}' "$installed";;
--prefix) echo "$BREW_PREFIX";;
*) exit 1;;
esac`), 0o700))
	cfg := &schema.AtmosConfiguration{Toolchain: schema.Toolchain{VersionsFile: filepath.Join(root, ".tool-versions"), InstallPath: root, Prefer: []string{"brew"}, Registries: []schema.ToolchainRegistry{{Name: "project", Type: "atmos", Tools: map[string]any{
		"project/absent": map[string]any{"type": "system", "managers": map[string]any{"brew": "absent"}},
		"project/ready":  map[string]any{"type": "system", "managers": map[string]any{"brew": "ready"}},
	}}}}}
	prev := toolchain.GetAtmosConfig()
	toolchain.SetAtmosConfig(cfg)
	t.Cleanup(func() { toolchain.SetAtmosConfig(prev) })
	reg, err := createSearchRegistry("project")
	require.NoError(t, err)
	for _, installed := range []bool{true, false} {
		results, err := performSearch(t.Context(), reg, "project", searchFlags{installedOnly: installed, availableOnly: !installed})
		require.NoError(t, err)
		require.Len(t, results, 1)
		want := "absent"
		if installed {
			want = "ready"
		}
		require.Equal(t, want, results[0].RepoName)
	}
	require.NoError(t, os.WriteFile(brew, []byte("#!/bin/sh\necho 'broken database' >&2\nexit 1\n"), 0o700))
	_, err = performSearch(t.Context(), reg, "project", searchFlags{availableOnly: true})
	require.ErrorContains(t, err, "broken database")
	cfg.Toolchain.Prefer = []string{"unknown"}
	_, err = performSearch(t.Context(), reg, "project", searchFlags{installedOnly: true})
	require.ErrorContains(t, err, "unknown")
}

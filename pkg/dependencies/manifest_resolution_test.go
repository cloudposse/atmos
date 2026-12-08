package dependencies

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/lockfile"
)

func TestExplicitNativeOverridesSystemManifest(t *testing.T) {
	cfg, _ := systemEnvironmentFixture(t, "system:jq 1.7.1\n")
	cfg.Toolchain.Registries[0].Tools["jqlang/jq"] = map[string]any{"type": "github_release", "asset": "jq"}
	native := installedDefaultBinary(t, cfg, "jqlang", "jq", "1.8")
	for _, policy := range schema.ToolchainInstallValues {
		cfg.Toolchain.Install = policy
		env, err := ForDependencies(cfg, map[string]string{"jqlang/jq": "1.8"})
		require.NoError(t, err)
		require.Equal(t, native, env.Resolve("jq"))
	}
}

func TestDistinctManifestProvidersConflictAtExecutable(t *testing.T) {
	for _, version := range []string{"1.7.1", "1.8"} {
		cfg, _ := systemEnvironmentFixture(t, "system:jq 1.7.1\nexample/jq "+version+"\n")
		cfg.Toolchain.Registries[0].Tools["jqlang/jq"] = map[string]any{"type": "github_release", "asset": "jq"}
		installedDefaultBinary(t, cfg, "example", "jq", version)
		_, err := ForWorkflow(cfg, nil)
		require.ErrorIs(t, err, errUtils.ErrDependencyResolution)
		require.ErrorContains(t, err, "example/jq")
		require.ErrorContains(t, err, "system:jq")
	}
}

func TestManifestIntersectionDistributesOverAlternatives(t *testing.T) {
	cfg, _ := defaultsFixture(t, "a >=1.5.0\nb ~1.2.0||^2.0.0\n")
	cfg.Toolchain.Aliases["a"], cfg.Toolchain.Aliases["b"] = "acme/tool", "acme/tool"
	installedDefaultBinary(t, cfg, "acme", "tool", "1.2.3")
	env, err := ForInstalledProjectTools(cfg)
	require.NoError(t, err)
	require.Empty(t, env.ToolchainDirs())
	binary := installedDefaultBinary(t, cfg, "acme", "tool", "2.1.0")
	env, err = ForInstalledProjectTools(cfg)
	require.NoError(t, err)
	require.Equal(t, binary, env.Resolve("tool"))
}

func TestColdCatalogSelectedExecutable(t *testing.T) {
	const selector = "mise:team/scanner"
	cfg, _ := defaultsFixture(t, selector+" 0.59.1\n")
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	body := []byte(`backends=["aqua:terraform-linters/tflint"]`)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "registry/scanner.toml", Size: int64(len(body)), Mode: 0o600}))
	_, err := tw.Write(body)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write(archive.Bytes())
	}))
	t.Cleanup(server.Close)
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{Type: "mise", Name: "team", Source: server.URL}}
	pins := map[string]string{selector: "0.59.1"}
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	require.Empty(t, ForTool(cfg, pins, "tflint"))
	require.Zero(t, calls.Load())
	cfg.Toolchain.Install = schema.ToolchainInstallAuto
	require.Equal(t, pins, ForTool(cfg, pins, "tflint"))
	require.EqualValues(t, 1, calls.Load())
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	require.Equal(t, pins, ForTool(cfg, pins, "tflint"))
	require.EqualValues(t, 1, calls.Load())
	cfg.Toolchain.Install = schema.ToolchainInstallAuto
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	var ensured map[string]string
	_, err = forComponent(cfg, "terraform", nil, map[string]any{"command": "tflint"}, withEnsureTools(func(d map[string]string) error {
		ensured = d
		return nil
	}))
	require.NoError(t, err)
	require.Equal(t, pins, ensured)
	require.EqualValues(t, 2, calls.Load())
}

func TestBoundedMiseDependencyCandidates(t *testing.T) {
	const tool = "mise:team/cli"
	source := t.TempDir()
	body := []byte(`backends=[{full="aqua:new/cli", min_version="1.5", max_version="1.7"}, {full="aqua:old/cli", max_version="1.4"}]`)
	require.NoError(t, os.WriteFile(filepath.Join(source, "cli.toml"), body, 0o600))
	cfg, _ := defaultsFixture(t, tool+" >=1.0.0\n")
	cfg.Toolchain.Registries = []schema.ToolchainRegistry{{Type: "mise", Name: "team", Source: source}}
	deps := map[string]string{tool: ">=1 <2"}
	for _, version := range []string{"1.3.0", "1.9.0"} {
		installedDefaultBinary(t, cfg, "old", "cli", version)
	}
	installedDefaultBinary(t, cfg, "new", "cli", "1.8.0")
	best := installedDefaultBinary(t, cfg, "new", "cli", "1.5.0")
	i := NewInstaller(cfg)
	require.NoError(t, i.EnsureTools(deps))
	require.Equal(t, "1.5.0", deps[tool])
	ids := newToolIdentity(cfg, &envConfig{})
	merged, err := ids.mergeScope(nil, map[string]string{tool: ">=1 <2", "new/cli": "1.5.0"})
	require.NoError(t, err)
	require.Len(t, merged, 1)
	for _, version := range merged {
		require.Equal(t, "1.5.0", version)
	}
	cfg.Toolchain.Install = schema.ToolchainInstallNever
	env, err := ForExplicitDependencies(cfg, map[string]string{tool: ">=1 <2"})
	require.NoError(t, err)
	require.Equal(t, best, env.Resolve("cli"))
	env, err = ForInstalledProjectTools(cfg)
	require.NoError(t, err)
	require.Equal(t, best, env.Resolve("cli"))
	cfg.Toolchain.InstallPath = t.TempDir()
	cfg.Toolchain.Install = schema.ToolchainInstallAuto
	i = NewInstaller(cfg, WithVersionLister(&mockVersionLister{getAvailableVersionsFunc: func(owner, repo string) ([]string, error) {
		switch owner {
		case "new":
			return []string{"1.4.0", "1.6.0", "1.8.0"}, nil
		case "old":
			return []string{"1.4.0", "1.9.0"}, nil
		}
		return nil, errors.New("unexpected version source")
	}}))
	v, err := i.resolveOneConstraint(tool, ">=1 <2")
	require.NoError(t, err)
	require.Equal(t, "1.6.0", v)

	cfg.Toolchain.FrozenLockFile = true
	cfg.Toolchain.LockFile = filepath.Join(t.TempDir(), "frozen.yaml")
	locks := lockfile.New()
	for _, pin := range []struct{ owner, version string }{{"new", "1.6.0"}, {"old", "1.9.0"}} {
		entry := locks.GetOrCreateTool(pin.owner + "/cli").GetOrCreateVersion(pin.version)
		entry.Platforms[runtime.GOOS+"_"+runtime.GOARCH] = &lockfile.PlatformEntry{URL: "https://example.org/artifact", Checksum: "fixture"}
	}
	require.NoError(t, lockfile.Save(cfg.Toolchain.LockFile, locks))
	i = NewInstaller(cfg, WithVersionLister(&mockVersionLister{getAvailableVersionsFunc: func(_, _ string) ([]string, error) {
		t.Fatal("frozen version selection consulted a remote source")
		return nil, nil
	}}))
	v, err = i.resolveOneConstraint(tool, ">=1 <2")
	require.NoError(t, err)
	require.Equal(t, "1.6.0", v)
	_, err = i.resolveOneConstraint(tool, ">1.7")
	require.ErrorIs(t, err, errUtils.ErrFrozenLockfile)
}

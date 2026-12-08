package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/data"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain"
	toolchainregistry "github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/stretchr/testify/require"
)

var (
	_ = schema.AtmosConfiguration{Toolchain: schema.Toolchain{}}
	_ = schema.Toolchain{Registries: []schema.ToolchainRegistry{}}
	_ = schema.ToolchainRegistry{Name: "", Type: "", Tools: map[string]any{}}
)

func TestListConfiguredNamedRegistry(t *testing.T) {
	old := toolchain.GetAtmosConfig()
	t.Cleanup(func() { toolchain.SetAtmosConfig(old) })
	toolchain.SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{Registries: []schema.ToolchainRegistry{{Name: "local", Type: "atmos", Tools: map[string]any{"local/test": map[string]any{"type": "http", "url": "https://example.invalid/tool", "format": "raw"}}}}}})
	t.Setenv("ATMOS_XDG_CACHE_HOME", t.TempDir())
	output := &bytes.Buffer{}
	streams := &registryListStreams{output: output}
	ioCtx, err := iolib.NewContext(iolib.WithStreams(streams))
	require.NoError(t, err)
	data.InitWriter(ioCtx)
	t.Cleanup(data.Reset)

	require.NoError(t, listRegistryTools(context.Background(), "local", &ListOptions{Format: "json", Limit: 50, Sort: "name"}))
	var tools []*toolchainregistry.Tool
	require.NoError(t, json.Unmarshal(output.Bytes(), &tools))
	require.Len(t, tools, 1)
	require.Equal(t, "local", tools[0].RepoOwner)
	require.Equal(t, "test", tools[0].RepoName)
	output.Reset()
	require.NoError(t, listConfiguredRegistries(context.Background(), &ListOptions{Format: "json"}))
	var registries []toolchainregistry.ConfiguredRegistryInfo
	require.NoError(t, json.Unmarshal(output.Bytes(), &registries))
	require.Contains(t, registries, toolchainregistry.ConfiguredRegistryInfo{Name: "local", Type: "atmos"})
	require.ErrorIs(t, listRegistryTools(context.Background(), "missing", &ListOptions{Format: "json", Limit: 50}), toolchainregistry.ErrUnknownRegistry)
	for _, empty := range [][]*toolchainregistry.Tool{nil, {}} {
		output.Reset()
		require.NoError(t, outputSearchResults(empty, "missing", searchFlags{format: "json"}))
		require.JSONEq(t, "[]", output.String())
	}
}

type registryListStreams struct{ output *bytes.Buffer }

func (s *registryListStreams) Input() io.Reader     { return nil }
func (s *registryListStreams) Output() io.Writer    { return s.output }
func (s *registryListStreams) Error() io.Writer     { return io.Discard }
func (s *registryListStreams) RawOutput() io.Writer { return s.output }
func (s *registryListStreams) RawError() io.Writer  { return io.Discard }

func TestSearchConfiguredManagerPackageName(t *testing.T) {
	old := toolchain.GetAtmosConfig()
	t.Cleanup(func() { toolchain.SetAtmosConfig(old) })
	toolchain.SetAtmosConfig(&schema.AtmosConfiguration{Toolchain: schema.Toolchain{
		Registries: []schema.ToolchainRegistry{{
			Name: "project", Type: "atmos", Tools: map[string]any{
				"project/headers": map[string]any{
					"type": "system", "managers": map[string]any{"apt": "libssl-dev"},
				},
			},
		}},
	}})
	for _, name := range []string{"", "project"} {
		reg, err := createSearchRegistry(name)
		require.NoError(t, err)
		matches, err := performSearch(context.Background(), reg, "libssl-dev", searchFlags{})
		require.NoError(t, err)
		require.Len(t, matches, 1)
		require.Equal(t, "headers", matches[0].RepoName)
	}
}

func TestMiseDiscoveryTable(t *testing.T) {
	tool := &toolchainregistry.Tool{Name: "demo", Locator: "mise:catalog/demo", Type: "mise", Backend: "aqua:upstream/demo", Registry: "catalog", RepoOwner: "upstream", RepoName: "demo"}
	rows, widths := buildSearchRows([]*toolchainregistry.Tool{tool}, nil, nil)
	require.Equal(t, "mise:catalog/demo", rows[0].toolName)
	require.Equal(t, "mise (aqua:upstream/demo)", rows[0].toolType)
	require.GreaterOrEqual(t, widths.toolType, len(rows[0].toolType))
	listed, w := buildToolRows([]*toolchainregistry.Tool{tool}, nil, nil)
	require.Equal(t, rows[0].toolType, listed[0].toolType)
	require.GreaterOrEqual(t, w.tType, len(listed[0].toolType))
}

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
	// A higher priority catalog defines both IDs with their package mappings
	// reversed. Filtering the named "project" result must inspect its own recipe.
	cfg.Toolchain.Registries = append(cfg.Toolchain.Registries, schema.ToolchainRegistry{Name: "other", Type: "atmos", Priority: 200, Tools: map[string]any{
		"project/absent": map[string]any{"type": "system", "managers": map[string]any{"brew": "ready"}},
		"project/ready":  map[string]any{"type": "system", "managers": map[string]any{"brew": "absent"}},
	}})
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

func TestSearchShowsUnsupportedBackend(t *testing.T) {
	unsupported := &toolchainregistry.Tool{Type: "mise", Name: "node", Locator: "mise:team/node", Unavailable: "no supported mise backend (core:node)"}
	supported := &toolchainregistry.Tool{Type: "mise", Name: "jq", Locator: "mise:team/jq", Backend: "aqua:jqlang/jq"}
	table := buildSearchTable([]*toolchainregistry.Tool{unsupported, supported})
	require.Contains(t, table, "unsupported backend")
	require.Contains(t, table, "aqua:jqlang/jq")
	showInstallHint([]*toolchainregistry.Tool{unsupported})
	showInstallHint([]*toolchainregistry.Tool{unsupported, supported})
}

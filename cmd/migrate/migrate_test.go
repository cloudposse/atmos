package migrate

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/schema"
)

// The assessment CLI must work without linking any adoption adapter.
func TestStatelessGuide(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the stateless native plugin")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	fixture := "../../sdk/plugin/testdata/migration"
	manifest, err := os.ReadFile(filepath.Join(fixture, "plugin.yaml"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "plugin.yaml"), manifest, 0o600))
	bin := filepath.Join(root, "bin", runtime.GOOS+"-"+runtime.GOARCH, "plugin")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
	build.Dir = fixture
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	data, err := os.ReadFile(bin)
	require.NoError(t, err)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	t.Setenv("PATH", t.TempDir())
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	cmd := NewCommand(cfg)
	cmd.SetContext(t.Context())
	require.NoError(t, cmd.Flags().Set("accessible", "true"))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(io.MultiReader(strings.NewReader(root+"\n"), strings.NewReader(fmt.Sprintf("%x\n", sha256.Sum256(data))), strings.NewReader("y\n"), strings.NewReader("docs\n")))
	require.NoError(t, RunGuide(cmd, cfg), out.String())
	require.Contains(t, out.String(), "Discovery only")
	require.NotContains(t, out.String(), "Credential host")
	require.NotContains(t, out.String(), "engine")
	require.NotContains(t, out.String(), "backend")
	require.NoFileExists(t, filepath.Join(cfg.BasePath, "atmos.yaml"))
	i, err := migration.Load(cfg.BasePath, guidedProject)
	require.NoError(t, err)
	require.Empty(t, i.Source.Adapter)
	require.Equal(t, "sites", i.Source.Name)
	require.Equal(t, "docs", i.Organization)
	require.Len(t, i.Units, 2)
	require.Equal(t, "site-a", i.Units[0].ID)
	for _, name := range []string{"plan", "adopt", "verify", "rehearse"} {
		found, _, _ := cmd.Find([]string{name})
		require.Same(t, cmd, found)
	}
}

func TestAdapterBoundaries(t *testing.T) {
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	w := NewGuide(NewCommand(cfg), cfg, nil)
	a := Adapter{Name: "example", Resume: func(string) (*Checkpoint, error) {
		return &Checkpoint{Source: migration.Source{Adapter: "example"}}, nil
	}}
	require.ErrorIs(t, w.resume([]Adapter{a, a}), ErrUnsupportedAdapter)
	w = NewGuide(NewCommand(cfg), cfg, nil)
	a.Name = "other"
	require.ErrorIs(t, w.resume([]Adapter{a}), ErrUnsupportedAdapter)
	a.Login = func(string) (string, error) { t.Fatal("credential callback invoked"); return "", nil }
	adapters := registry{a}
	require.Nil(t, adapters.login("unknown"))
	require.Nil(t, adapters.login(""))
	require.NotNil(t, adapters.login("other"))
}

func TestDiscoveryHostOverride(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the stateless native plugin")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	fixture := "../../sdk/plugin/testdata/migration"
	for _, name := range []string{"main.go", "plugin.yaml"} {
		b, err := os.ReadFile(filepath.Join(fixture, name))
		require.NoError(t, err)
		if name == "plugin.yaml" {
			b = append(b, []byte("\n          credential_host: default.invalid\n")...)
		}
		require.NoError(t, os.WriteFile(filepath.Join(root, name), b, 0o600))
	}
	bin := filepath.Join(root, "bin", runtime.GOOS+"-"+runtime.GOARCH, "plugin")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, filepath.Join(root, "main.go"))
	build.Dir = fixture
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	data, err := os.ReadFile(bin)
	require.NoError(t, err)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	cmd := NewCommand(cfg)
	cmd.SetContext(t.Context())
	require.NoError(t, cmd.Flags().Set("accessible", "true"))
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(io.MultiReader(strings.NewReader(root+"\n"), strings.NewReader("approved.invalid\n"), strings.NewReader(fmt.Sprintf("%x\n", sha256.Sum256(data))), strings.NewReader("y\n"), strings.NewReader("docs\n")))
	require.NoError(t, RunGuide(cmd, cfg), out.String())
	require.Contains(t, out.String(), "approved.invalid")
	_, err = migration.Load(cfg.BasePath, guidedProject)
	require.NoError(t, err)
}

func TestGuidedConfigurationUsesCurrentDirectoryBelowInheritedProject(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	child := filepath.Join(parent, "fresh")
	require.NoError(t, os.Mkdir(child, 0o700))
	t.Chdir(child)
	t.Setenv("ATMOS_CONFIG", "")
	t.Setenv("ATMOS_CONFIG_PATH", "")
	t.Setenv("ATMOS_CLI_CONFIG_PATH", "")
	t.Setenv("ATMOS_BASE_PATH", "")
	cfg := &schema.AtmosConfiguration{BasePathConfigDir: parent}
	cmd := NewCommand(cfg)
	got := guidedConfiguration(cmd, cfg)
	require.Equal(t, child, got.BasePathConfigDir)
	require.Equal(t, parent, cfg.BasePathConfigDir)
	for _, name := range []string{"config", "config-path"} {
		explicit := NewCommand(cfg)
		explicit.Flags().StringSlice(name, nil, "")
		require.NoError(t, explicit.Flags().Set(name, parent))
		require.Same(t, cfg, guidedConfiguration(explicit, cfg))
	}
	for _, key := range []string{"ATMOS_CONFIG", "ATMOS_CONFIG_PATH"} {
		t.Setenv(key, parent)
		require.Same(t, cfg, guidedConfiguration(cmd, cfg))
		t.Setenv(key, "")
	}
	t.Setenv("ATMOS_CLI_CONFIG_PATH", parent)
	require.Same(t, cfg, guidedConfiguration(cmd, cfg))
}

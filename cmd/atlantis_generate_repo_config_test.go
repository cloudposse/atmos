package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/data"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

func setupAtlantisRepoConfig(t *testing.T) {
	t.Helper()
	NewTestKit(t)
	// Merge persistent flags before setting them, even when this test runs alone.
	require.NoError(t, atlantisGenerateRepoConfigCmd.ParseFlags(nil))
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(filepath.Join("..", "examples", "demo-atlantis"))))
	t.Chdir(dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", dir)
	t.Setenv("ATMOS_BASE_PATH", dir)
}

func TestAtlantisGenerateRepoConfigCmd(t *testing.T) {
	setupAtlantisRepoConfig(t)
	cmd := atlantisGenerateRepoConfigCmd
	stdout, stderr := captureStdoutStderr(t, func() {
		ui.ReinitFormatter()
		require.NoError(t, cmd.RunE(cmd, nil))
	})
	require.Empty(t, stdout)
	require.Contains(t, ansi.Strip(stderr), "Generated atlantis.yaml with 2 projects.")
	original, err := os.ReadFile("atlantis.yaml")
	require.NoError(t, err)
	var config schema.AtlantisConfigOutput
	require.NoError(t, yaml.Unmarshal(original, &config))
	require.Equal(t, 3, config.Version)
	require.Len(t, config.Projects, 2)
	require.ElementsMatch(t, []string{"demo-hello", "qa-hello"}, []string{config.Projects[0].Name, config.Projects[1].Name})

	require.NoError(t, cmd.Flags().Set("config-template", "missing"))
	stderr = captureUIStderr(t, func() {
		require.ErrorIs(t, cmd.RunE(cmd, nil), errUtils.ErrAtlantisRepositoryConfig)
	})
	require.NotContains(t, stderr, "Generated ")
	after, err := os.ReadFile("atlantis.yaml")
	require.NoError(t, err)
	require.Equal(t, original, after)
}

func TestAtlantisRepoConfigOutput(t *testing.T) {
	for _, tc := range []struct {
		name, output, components, message string
	}{
		{"override", "selected.yaml", "", "Generated selected.yaml with 1 project."},
		{"empty", "empty.yaml", "missing", "Generated empty.yaml with 0 projects."},
		{"write failure", ".", "", ""},
		{"stdout", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupAtlantisRepoConfig(t)
			if tc.output == "" {
				config, err := os.ReadFile("atmos.yaml")
				require.NoError(t, err)
				withoutPath := strings.Replace(string(config), "path: atlantis.yaml", "path: ''", 1)
				require.NoError(t, os.WriteFile("atmos.yaml", []byte(withoutPath), 0o600))
			}
			cmd := atlantisGenerateRepoConfigCmd
			require.NoError(t, cmd.Flags().Set("output-path", tc.output))
			require.NoError(t, cmd.Flags().Set("components", tc.components))
			require.NoError(t, cmd.Flags().Set("labels", "atlantis:true"))
			var runErr error
			stdout, stderr := captureStdoutStderr(t, func() {
				ctx, err := iolib.NewContext()
				require.NoError(t, err)
				data.InitWriter(ctx)
				ui.InitFormatter(ctx)
				runErr = cmd.RunE(cmd, nil)
			})
			require.NoFileExists(t, "atlantis.yaml")
			if tc.output == "." {
				require.Error(t, runErr)
			} else {
				require.NoError(t, runErr)
			}
			if tc.message != "" {
				require.Contains(t, ansi.Strip(stderr), tc.message)
				require.FileExists(t, tc.output)
			} else {
				require.NotContains(t, stderr, "Generated ")
			}
			if tc.output != "" {
				require.Empty(t, stdout)
				return
			}
			var config schema.AtlantisConfigOutput
			require.NoError(t, yaml.Unmarshal([]byte(stdout), &config))
			require.Len(t, config.Projects, 1)
			require.Equal(t, "demo-hello", config.Projects[0].Name)
		})
	}
}

func TestAtlantisRepoConfigLiteralPath(t *testing.T) {
	paths := []string{"((hello)).yaml", "==hello==.yaml", "[hello](world).yaml", "`foo``bar`.yaml", "__prod__.yaml", "~~test~~.yaml", "a&amp;b.yaml"}
	if runtime.GOOS != "windows" {
		// Windows forbids asterisks in file names.
		paths = append(paths, "foo**bold**.yaml")
	}
	for _, mode := range []string{"plain", "color"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("NO_COLOR", "1")
			if mode == "color" {
				t.Setenv("NO_COLOR", "")
				t.Setenv("ATMOS_NO_COLOR", "")
				t.Setenv("ATMOS_FORCE_COLOR", "1")
			}
			for _, path := range paths {
				t.Run(path, func(t *testing.T) {
					setupAtlantisRepoConfig(t)
					cmd := atlantisGenerateRepoConfigCmd
					require.NoError(t, cmd.Flags().Set("output-path", path))
					stdout, stderr := captureStdoutStderr(t, func() {
						ui.ReinitFormatter()
						require.NoError(t, cmd.RunE(cmd, nil))
					})
					require.Empty(t, stdout)
					plain := ansi.Strip(stderr)
					require.Equal(t, mode == "color", stderr != plain)
					require.Equal(t, "✓ Generated "+path+" with 2 projects.\n", plain)
					raw, err := os.ReadFile(path)
					require.NoError(t, err)
					var config schema.AtlantisConfigOutput
					require.NoError(t, yaml.Unmarshal(raw, &config))
					require.Len(t, config.Projects, 2)
					require.ElementsMatch(t, []string{"demo-hello", "qa-hello"}, []string{config.Projects[0].Name, config.Projects[1].Name})
					for _, project := range config.Projects {
						require.Contains(t, project.Autoplan.WhenModified, path)
					}
				})
			}
		})
	}
}

func TestAtlantisRepoConfigRespectsUISuppression(t *testing.T) {
	setupAtlantisRepoConfig(t)
	defer iolib.SuppressUI()()
	cmd := atlantisGenerateRepoConfigCmd
	stderr := captureUIStderr(t, func() {
		require.NoError(t, cmd.RunE(cmd, nil))
	})
	require.NotContains(t, stderr, "Generated ")
	require.FileExists(t, "atlantis.yaml")
}

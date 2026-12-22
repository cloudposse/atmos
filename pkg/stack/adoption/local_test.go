package adoption

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestLocalComponentMissingBase(t *testing.T) {
	for _, tc := range []struct {
		name, config, configuredBase string
		infer                        bool
	}{
		{"unconfigured default", StarterConfig, "components/packer", true},
		{"explicit default", "components:\n  packer:\n    base_path: components/packer\n", "components/packer", false},
		{"inherited nondefault", StarterConfig, "inherited/images", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			configFile := guidanceFile(t, root, "atmos.yaml", tc.config)
			source := filepath.Join(root, "existing", "image")
			require.NoError(t, os.MkdirAll(source, 0o700))
			r := Registration{Project: root, Stack: "dev", Config: &schema.AtmosConfiguration{}, Output: io.Discard}
			r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
			r.Config.StacksBaseAbsolutePath = filepath.Join(root, "stacks")
			c := LocalComponent{Kind: "packer", Dir: source, ConfiguredBase: filepath.FromSlash(tc.configuredBase), Entry: func(dir, base string) (map[string]any, error) {
				require.Equal(t, source, dir)
				require.Equal(t, filepath.Dir(source), base)
				return map[string]any{"metadata": map[string]any{"component": "image"}}, nil
			}}
			err = r.WriteLocalComponent(&c)
			data, readErr := os.ReadFile(configFile)
			require.NoError(t, readErr)
			if tc.infer {
				require.NoError(t, err)
				require.Contains(t, string(data), "base_path: existing")
				require.FileExists(t, filepath.Join(root, "stacks", "dev.yaml"))
			} else {
				require.ErrorIs(t, err, errUtils.ErrInvalidStackConfig)
				require.ErrorContains(t, err, "missing configured packer component base")
				require.Equal(t, tc.config, string(data))
				require.NoDirExists(t, filepath.Join(root, "stacks"))
			}
		})
	}
}

func TestLocalComponentRejectsUnsafeDestinations(t *testing.T) {
	for _, tc := range []struct {
		name, manifest, config string
		want                   string
	}{
		{"shared manifest", "import: [catalog]\n", "", "not a standalone manifest"},
		{"conflicting entry", "components:\n  scheduler:\n    app: scalar\n", "", "cannot unmarshal"},
		{"new configuration appeared", "", "base_path: elsewhere\n", "configuration appeared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			r := Registration{Project: root, Stack: "dev", Output: io.Discard}
			manifest := guidanceFile(t, root, "stacks/dev.yaml", tc.manifest)
			configFile := filepath.Join(root, "atmos.yaml")
			if tc.config != "" {
				guidanceFile(t, root, "atmos.yaml", tc.config)
			}
			c := LocalComponent{Dir: root, Kind: "scheduler", Name: "app", Entry: func(_, _ string) (map[string]any, error) {
				return map[string]any{"command": "handler"}, nil
			}}
			require.ErrorContains(t, r.WriteLocalComponent(&c), tc.want)
			data, err := os.ReadFile(manifest)
			require.NoError(t, err)
			require.Equal(t, tc.manifest, string(data))
			data, err = os.ReadFile(configFile)
			if tc.config == "" {
				require.ErrorIs(t, err, os.ErrNotExist)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.config, string(data))
			}
		})
	}
}

func TestLocalComponentEntryErrorLeavesNewProjectUntouched(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	r := Registration{Project: root, Stack: "dev", Output: io.Discard}
	failure := errors.New("invalid native template")
	c := LocalComponent{Dir: root, Kind: "scheduler", Entry: func(_, _ string) (map[string]any, error) { return nil, failure }}
	require.ErrorIs(t, r.WriteLocalComponent(&c), failure)
	require.NoFileExists(t, filepath.Join(root, "atmos.yaml"))
	require.NoDirExists(t, filepath.Join(root, "stacks"))
}

func TestLocalComponentPathCollisions(t *testing.T) {
	for _, tc := range []struct {
		path      string
		directory bool
		want      string
	}{
		{"atmos.yaml", true, "expected a regular file"},
		{"stacks", false, "expected a directory"},
		{"stacks/dev.yaml", true, "expected a regular file"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			blocker := filepath.Join(root, tc.path)
			if tc.directory {
				require.NoError(t, os.MkdirAll(blocker, 0o700))
			} else {
				guidanceFile(t, root, tc.path, "user file")
			}
			r := Registration{Project: root, Stack: "dev", Output: io.Discard}
			component := LocalComponent{Dir: root, Kind: "scheduler", Entry: func(_, _ string) (map[string]any, error) {
				t.Fatal("the adapter should only build an entry after the destination is verified")
				return nil, nil
			}}
			err = r.WriteLocalComponent(&component)
			require.ErrorIs(t, err, errUtils.ErrInvalidStackConfig)
			require.ErrorContains(t, err, tc.want)
			require.ErrorContains(t, err, blocker)
		})
	}
}

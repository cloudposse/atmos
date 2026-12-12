package sourcetest

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestWriteProjectEncodesTheBasePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows paths cannot contain a double quote")
	}
	// A temporary directory whose path needs YAML escaping. Go creates each test's temporary
	// root under GOTMPDIR, so the subtest's project is created inside it.
	parent := filepath.Join(t.TempDir(), `tmp "quoted": dir`)
	require.NoError(t, os.MkdirAll(parent, 0o755))
	t.Setenv("GOTMPDIR", parent)

	t.Run("project", func(t *testing.T) {
		project := WriteProject(t)
		require.Contains(t, project.Dir, `tmp "quoted": dir`, "the project must be inside the quoted directory")

		content, err := os.ReadFile(filepath.Join(project.Dir, "atmos.yaml"))
		require.NoError(t, err)
		var config struct {
			BasePath string `yaml:"base_path"`
		}
		require.NoError(t, yaml.Unmarshal(content, &config), "atmos.yaml must stay valid YAML")
		require.Equal(t, filepath.ToSlash(project.Dir), config.BasePath)
	})
}

func TestLeaksPathChecksDecodedScalars(t *testing.T) {
	t.Parallel()
	dir := `C:\work\project`
	tests := map[string]struct {
		text string
		want bool
	}{
		"plain text":                 {text: "path: C:\\work\\project\\stacks\n", want: true},
		"escaped in a quoted scalar": {text: "path: \"C:\\\\work\\\\project\\\\stacks\"\n", want: true},
		"escaped in a quoted key":    {text: "\"C:\\\\work\\\\project\": x\n", want: true},
		"no project path":            {text: "path: !env \"AWS_REGION\"\n", want: false},
		"another directory, escaped": {text: "path: \"C:\\\\Users\"\n", want: false},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			leaked, err := leaksPath(test.text, dir)
			require.NoError(t, err)
			require.Equal(t, test.want, leaked)
		})
	}
}

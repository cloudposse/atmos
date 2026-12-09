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
	// A temporary directory whose path needs YAML escaping.
	parent := filepath.Join(t.TempDir(), `tmp "quoted": dir`)
	require.NoError(t, os.MkdirAll(parent, 0o755))
	t.Setenv("TMPDIR", parent)

	project := WriteProject(t)

	content, err := os.ReadFile(filepath.Join(project.Dir, "atmos.yaml"))
	require.NoError(t, err)
	var config struct {
		BasePath string `yaml:"base_path"`
	}
	require.NoError(t, yaml.Unmarshal(content, &config), "atmos.yaml must stay valid YAML")
	require.Equal(t, filepath.ToSlash(project.Dir), config.BasePath)
}

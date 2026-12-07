package step

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/stretchr/testify/require"
)

func TestScriptSystemDependencyScope(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixtures")
	}
	initShellTestIO(t)
	root := t.TempDir()
	cfg := &schema.AtmosConfiguration{BasePathAbsolute: root, Toolchain: schema.Toolchain{InstallPath: root, Prefer: []string{"atmos"}, Aliases: map[string]string{"json": "system:acme/jq"}, Install: schema.ToolchainInstallNever}}
	t.Setenv("ATMOS_XDG_CACHE_HOME", root)
	dir := filepath.Join(root, "bin", "acme", "jq", "1.7")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "jq"), []byte("#!/bin/sh\necho selected"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "jq"), []byte("#!/bin/sh\necho shadow"), 0o700))
	t.Setenv("PATH", root)
	vars := NewVariables()
	vars.AtmosConfig = cfg
	run := func(source string) (*StepResult, error) {
		return (&ScriptHandler{}).Execute(t.Context(), &schema.WorkflowStep{Name: "tools", Type: schema.TaskTypeScript, Interpreter: "starlark", Output: "none", WorkingDirectory: root, Script: source}, vars)
	}
	result, err := run(`dependencies.tools("json","1.7")
output = [exec.run(["jq"],output="capture").stdout.strip(),exec.run(["/bin/sh","-c","jq"],output="capture").stdout.strip()]`)
	require.NoError(t, err)
	require.JSONEq(t, `["selected","selected"]`, result.Value)
	_, err = run(`dependencies.tools("json","1.7")
dependencies.tools("system:acme/jq","1.6")`)
	require.ErrorContains(t, err, "incompatible versions")
}

package adoption

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVariableFileValidation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	project := filepath.Join(root, "project")
	dir := filepath.Join(project, "component")
	manifest := guidanceFile(t, project, "stacks/dev.yaml", "components: {}\n")
	source, err := os.ReadFile(manifest)
	require.NoError(t, err)
	for name, body := range map[string]string{
		"bad.tfvars":           "value = [",
		"list.tfvars.json":     "[1, 2]",
		"wrong.txt":            "value = 3",
		"live{{input}}.tfvars": "value = 4",
	} {
		guidanceFile(t, dir, name, body)
	}
	outside := guidanceFile(t, root, "private.tfvars", "value=1")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "folder.tfvars"), 0o700))
	target := VarFileTarget{Dest: "components.terraform.net", File: manifest, Dir: dir, Extensions: []string{".tfvars", ".tfvars.json"}}
	for _, tc := range []struct{ ref, diagnostic string }{
		{"missing.tfvars", "relative to " + dir},
		{outside, "outside component base"},
		{"folder.tfvars", "expected a regular variable file"},
		{"wrong.txt", "unsupported variable file"},
		{"live{{input}}.tfvars", "literal include path"},
		{"bad.tfvars", "failed to process HCL file"},
		{"list.tfvars.json", "variable assignment map"},
	} {
		t.Run(filepath.Base(tc.ref), func(t *testing.T) {
			r := Registration{Project: project, VarFiles: []string{tc.ref}}
			data, err := r.AddVarFiles(source, target, false)
			require.ErrorContains(t, err, tc.diagnostic)
			require.Nil(t, data)
		})
	}
}

func TestVariableFileBesideManifest(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	input := guidanceFile(t, root, "stacks/vars/dev.tfvars", "color=\"green\"")
	manifest := filepath.Join(root, "stacks", "dev.yaml")
	r := Registration{Project: root, VarFiles: []string{input}}
	target := VarFileTarget{Dest: "components.terraform.app", Dir: root, File: manifest, Extensions: []string{".tfvars"}}
	written, err := r.AddVarFiles(nil, target, false)
	require.NoError(t, err)
	require.Contains(t, string(written), "!include ./vars/dev.tfvars")
}

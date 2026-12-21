package terraform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudposse/atmos/pkg/filelock"
	core "github.com/cloudposse/atmos/pkg/migration"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/stretchr/testify/require"
)

func TestReviewedOriginal(t *testing.T) {
	base := t.TempDir()
	src, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	raw := []byte("terraform {\n backend \"remote\" {\n hostname = \"private.invalid\"\n }\n required_version = \">= 1.0\"\n}\n")
	original := filepath.Join(src, "main.tf")
	require.NoError(t, os.WriteFile(original, raw, 0o600))
	for _, file := range []string{"a.tfstate", "terraform.tfvars", ".env", "credentials.tfrc.json"} {
		require.NoError(t, os.WriteFile(filepath.Join(src, file), []byte("sensitive"), 0o600))
	}
	p := Plan{Files: map[string]string{}, Targets: []Target{{Directory: "payments", Selection: adoption.Selection{ID: "ws"}}}}
	p.Targets[0].Stack = "dev"
	inputs := []Original{{Unit: "ws", Path: src, Directory: "payments", Stack: "dev"}}
	require.NoError(t, p.BindOriginals(base, inputs))
	require.NoDirExists(t, filepath.Join(base, "components"))
	require.Equal(t, []string{"main.tf"}, p.Targets[0].CopyFiles)
	require.Contains(t, string(p.Targets[0].config["main.tf"]), "required_version")
	plan, err := json.Marshal(p)
	require.NoError(t, err)
	require.NotContains(t, string(plan), "private.invalid")
	require.NotContains(t, string(plan), "sensitive")
	require.NoError(t, os.WriteFile(original, append(raw, '\n'), 0o600))
	require.ErrorIs(t, p.checkFiles(base, false), ErrChanged)
	require.NoError(t, os.WriteFile(original, raw, 0o600))
	require.NoError(t, p.publish(base))
	for _, suffix := range []string{".terraform.tfvars.json", ".planfile"} {
		require.NoError(t, createFile(base, "components/terraform/payments/dev-payments"+suffix, nil))
	}
	require.NoError(t, p.checkFiles(base, true))
	require.False(t, p.staged["payments"].isGeneratedRuntimeFile("payments-dev.planfile"))
	saved, err := os.ReadFile(original)
	require.NoError(t, err)
	require.Equal(t, raw, saved)
	require.ErrorIs(t, p.BindOriginals(base, append(inputs, Original{Unit: "other", Directory: "second", Path: src})), ErrInputs)
	require.NoError(t, os.Symlink(original, filepath.Join(src, "linked.tf")))
	_, err = stageOriginal(src, false)
	require.ErrorIs(t, err, errConfiguration)
}

func TestGuidedSessionBoundaries(t *testing.T) {
	base := t.TempDir()
	s := Session{Source: core.Source{Name: "source"}, Organization: "demo", Pin: "pin", Originals: []Original{{Unit: "ws", Directory: "demo"}}}
	require.NoError(t, s.Save(base))
	loaded, err := LoadSession(base)
	require.NoError(t, err)
	require.Equal(t, s, *loaded)
	name := filepath.Join(base, sessionPath)
	require.NoError(t, os.Chmod(name, 0o644))
	_, err = LoadSession(base)
	require.ErrorIs(t, err, ErrCollision)
	require.NoError(t, os.Remove(name))
	require.NoError(t, os.Symlink(filepath.Join(base, "absent"), name))
	require.ErrorIs(t, s.Save(base), ErrCollision)
	_, err = LoadSession(base)
	require.ErrorIs(t, err, ErrCollision)
}

func TestGuidedRootOverlap(t *testing.T) {
	project, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for _, path := range []string{filepath.Dir(project), filepath.Join(project, "components"), filepath.Join(project, "components", "terraform", "sibling")} {
		require.False(t, separateRoot(project, &Original{Path: path, Directory: "target"}))
	}
}

func TestNestedModuleSource(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dir := filepath.Join(base, "components", "terraform", "root")
	require.NoError(t, createFile(base, "components/terraform/root/main.tf", []byte(`module "a" { source = "./modules/a" }`)))
	require.NoError(t, createFile(dir, "modules/b/main.tf", []byte("terraform {}")))
	file := filepath.Join(dir, "modules", "a", "main.tf")
	require.NoError(t, createFile(dir, "modules/a/main.tf", []byte(`module "b" { source = "../b" }`)))
	_, err = stageOriginal(dir, false)
	require.NoError(t, err)
	_, _, err = configuration(base, "root")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(`module "outside" { source = "../../../outside" }`), privateFile))
	_, err = stageOriginal(dir, false)
	require.ErrorIs(t, err, errConfiguration)
	_, _, err = configuration(base, "root")
	require.ErrorIs(t, err, errConfiguration)
}

func TestGuidedSharedRootKeepsOriginalAndResumes(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	root := filepath.Join(base, "main.tf")
	original := []byte("terraform {}")
	require.NoError(t, os.WriteFile(root, original, privateFile))
	inputs := []Original{{Path: base, Directory: "payments", Unit: "ws"}}
	preview := func() *Plan {
		p := &Plan{Files: map[string]string{}, Targets: []Target{{Directory: "payments", Selection: adoption.Selection{ID: "ws"}}}}
		require.NoError(t, p.BindOriginals(base, inputs))
		return p
	}
	p := preview()
	require.NoDirExists(t, filepath.Join(base, "components"))
	require.NoError(t, p.publish(base))
	require.NoError(t, p.checkFiles(base, true))
	require.Equal(t, p.Digest, preview().Digest)
	got, err := os.ReadFile(root)
	require.NoError(t, err)
	require.Equal(t, original, got)
	copyPath := filepath.Join(base, "components", "terraform", "payments", "main.tf")
	require.NoError(t, os.WriteFile(copyPath, []byte("changed"), privateFile))
	require.ErrorIs(t, p.checkFiles(base, true), ErrCollision)
}

func TestRestartLocalLock(t *testing.T) {
	base := t.TempDir()
	s := Session{Phase: "copying", Destination: Destination{Backend: localBackend}}
	require.NoError(t, s.Save(base))
	path := filepath.Join(base, ".atmos", "migrations", "adoption.lock")
	release, ok, err := filelock.New(path).TryExclusive()
	require.NoError(t, err)
	require.True(t, ok)
	require.False(t, s.CanRestartLocalCopy(base))
	release()
	require.True(t, s.CanRestartLocalCopy(base))
	require.FileExists(t, path)
	require.NoError(t, createFile(base, "stacks/dev.yaml", nil))
	require.False(t, s.CanRestartLocalCopy(base))
}

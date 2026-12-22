package terraform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
)

func TestReplacementGuardsPreviousState(t *testing.T) {
	base := t.TempDir()
	const key = ".atmos/states/evaluation/old/terraform.tfstate"
	original := []byte("previous state bytes")
	require.NoError(t, createFile(base, key, original))
	require.NoError(t, checkPriorStateBytes(base, key, digest(original)))

	lock := filepath.Join(filepath.Dir(key), ".terraform.tfstate.lock.info")
	require.NoError(t, createFile(base, lock, nil))
	require.ErrorIs(t, checkPriorStateBytes(base, key, digest(original)), ErrLocked)
	require.NoError(t, os.Remove(filepath.Join(base, lock)))

	require.NoError(t, os.WriteFile(filepath.Join(base, key), []byte("changed"), 0o600))
	require.ErrorIs(t, checkPriorStateBytes(base, key, digest(original)), ErrCollision)
}

func TestReplacementRejectsUnmanagedStatePaths(t *testing.T) {
	for _, path := range []string{"../../../terraform.tfstate", "../../../.atmos/states/../terraform.tfstate", "/tmp/terraform.tfstate"} {
		_, err := priorLocalStateKey([]byte(`{"terraform":{"backend":{"local":{"path":"` + path + `"}}}}`))
		require.ErrorIs(t, err, ErrCollision, path)
	}
}

func TestReplacementChecksReviewedFilePresence(t *testing.T) {
	const file = "components/terraform/payments/backend.tf.json"
	const content = "new backend"
	for _, tc := range []struct {
		name   string
		prior  []byte
		actual []byte
		valid  bool
	}{
		{name: "missing at review and execution", valid: true},
		{name: "empty file appeared", actual: []byte{}},
		{name: "matching new content appeared", actual: []byte(content)},
		{name: "original disappeared", prior: []byte("old")},
		{name: "original unchanged", prior: []byte("old"), actual: []byte("old"), valid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			if tc.actual != nil {
				require.NoError(t, createFile(base, file, tc.actual))
			}
			p := Plan{
				Files:       map[string]string{file: content},
				replacement: &localReplacement{files: map[string][]byte{file: tc.prior}},
			}
			err := p.checkFiles(base, false)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrCollision)
			}
		})
	}
}

func priorCopyFixture(t *testing.T, base, key string) (Plan, Session, string) {
	t.Helper()
	const revision = "sv-original"
	snapshot := []byte("opaque snapshot")
	selection := adoption.Selection{Kind: workspaceUnit, ID: "ws-dev", Name: "dev", Revision: revision}
	target := Target{Selection: selection, Method: snapshotMethod, Directory: "dev", Name: "adopt-dev", Key: key, Fingerprint: digest(snapshot)}
	before := Session{
		Phase: "verified", Workspaces: []string{"ws-dev"},
		Originals:   []Original{{Unit: "ws-dev", Directory: "dev"}},
		Destination: Destination{Backend: localBackend, KeyTemplate: "evaluation/old/{id}/terraform.tfstate"},
	}
	p := Plan{Project: "guided", Destination: before.Destination}
	receipt := p.receipt(&target)
	target.Key = ".atmos/states/evaluation/new/ws-dev/terraform.tfstate"
	p.Targets = []Target{target}
	record := localStateRecord{Workspace: selection.ID, Name: selection.Name, Key: key, SHA256: digest(snapshot)}
	record.State.ID = revision
	data, err := json.Marshal(record)
	require.NoError(t, err)
	for path, content := range map[string][]byte{key: snapshot, key + ".metadata.json": data, receipt: []byte(record.SHA256)} {
		require.NoError(t, createFile(base, path, content))
	}
	return p, before, receipt
}

func TestReviewLocalReplacementRejectsUnsafeRecovery(t *testing.T) {
	const key = ".atmos/states/evaluation/old/ws-dev/terraform.tfstate"
	const backend = "components/terraform/dev/backend.tf.json"
	const stack = "stacks/deploy/dev.yaml"
	for _, tc := range []struct {
		name string
		path string
		data string
		err  error
	}{
		{name: "missing state record", path: key + ".metadata.json", err: ErrCollision},
		{name: "different state record", path: key + ".metadata.json", data: "{}", err: ErrCollision},
		{name: "different receipt", path: "receipt", data: "different", err: ErrCollision},
		{name: "modified state", path: key, data: "new bytes", err: ErrCollision},
		{name: "active state lock", path: filepath.Join(filepath.Dir(key), ".terraform.tfstate.lock.info"), data: "held", err: ErrLocked},
		{name: "modified backend", path: backend, data: "{}", err: ErrCollision},
		{name: "invalid stack", path: stack, data: "[", err: ErrCollision},
		{name: "customized stack", path: stack, data: "custom: true", err: ErrCollision},
		{name: "directory in place of backend", path: backend + "/nested", data: "keep", err: ErrCollision},
		{name: "directory in place of stack", path: stack + "/nested", data: "keep", err: ErrCollision},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			p, before, receipt := priorCopyFixture(t, base, key)

			path := tc.path
			if path == "receipt" {
				path = receipt
			}
			require.NoError(t, os.RemoveAll(filepath.Join(base, path)))
			if tc.data != "" {
				require.NoError(t, createFile(base, path, []byte(tc.data)))
			}
			require.ErrorIs(t, p.ReviewLocalReplacement(base, &before), tc.err)
			require.False(t, p.IsReplacingLocalEvaluation())
		})
	}
}

func TestLegacyStackFilesCanBeReplaced(t *testing.T) {
	const key = ".atmos/states/adopt-old/terraform.tfstate"
	previous := Session{Destination: Destination{Backend: localBackend, Engine: "tofu"}}
	target := Target{Directory: "dev", BackendKey: key}
	p := Plan{Destination: previous.Destination, Files: map[string]string{}}
	component, err := p.renderComponent(&target)
	require.NoError(t, err)
	stack := map[string]any{
		"vars":       map[string]any{"stage": "dev"},
		"components": map[string]any{"terraform": map[string]any{"dev": component}},
	}
	data, err := yaml.Marshal(stack)
	require.NoError(t, err)
	require.True(t, matchesPriorStack(data, &target, &previous, key))

	// Earlier scaffolds omitted the engine; recognize that shape without accepting custom fields.
	delete(component, "command")
	data, err = yaml.Marshal(stack)
	require.NoError(t, err)
	require.True(t, matchesPriorStack(data, &target, &previous, key))
}

func TestReplacementDoesNotOverwriteRecoveryBackup(t *testing.T) {
	base := t.TempDir()
	const file = "stacks/deploy/dev.yaml"
	files := map[string][]byte{file: []byte("old stack")}
	require.NoError(t, backUpGeneratedFiles(base, "backup", files))
	require.NoError(t, backUpGeneratedFiles(base, "backup", files))
	require.ErrorIs(t, backUpGeneratedFiles(base, "backup", map[string][]byte{file: []byte("different stack")}), ErrCollision)
	got, err := os.ReadFile(filepath.Join(base, "backup", file))
	require.NoError(t, err)
	require.Equal(t, files[file], got)
}

func TestDisplacedEditIsRecoverable(t *testing.T) {
	base := t.TempDir()
	for _, path := range []string{"components/terraform/app/backend.tf.json", "stacks/deploy/dev.yaml"} {
		require.NoError(t, createFile(base, path, []byte("intervening edit")))
		require.NoError(t, os.MkdirAll(filepath.Join(base, "backup"), 0o700))
		require.ErrorIs(t, displaceGeneratedFile(base, path, "backup", []byte("reviewed"), []byte("new")), ErrCollision)
		got, err := os.ReadFile(filepath.Join(base, path))
		require.NoError(t, err)
		require.Equal(t, "intervening edit", string(got))
	}
}

func TestReplacementPublicationProtectsReviewedInputs(t *testing.T) {
	const key = ".atmos/states/prior/terraform.tfstate"
	const path = "stacks/deploy/dev.yaml"
	for _, failure := range []string{"state", "stack", "backup", "missing-directory", "removed"} {
		t.Run(failure, func(t *testing.T) {
			base := t.TempDir()
			state, prior := []byte("reviewed state"), []byte("reviewed manifest")
			require.NoError(t, createFile(base, key, state))
			require.NoError(t, createFile(base, path, prior))
			plan := Plan{Project: "demo", Digest: "review", Files: map[string]string{path: "new manifest"}, replacement: &localReplacement{stateKey: key, stateSum: digest(state), files: map[string][]byte{path: prior}}}
			switch failure {
			case "state":
				plan.replacement.stateSum = digest([]byte("different state"))
			case "stack":
				plan.replacement.files[path] = []byte("other stack")
			case "backup":
				require.NoError(t, createFile(base, filepath.Join(".atmos", "migrations", "demo", "replacement-review", path), []byte("keep")))
			case "missing-directory":
				require.Error(t, displaceGeneratedFile(base, path, "missing/backup", prior, nil))
				return
			case "removed":
				require.NoError(t, os.Remove(filepath.Join(base, path)))
				require.ErrorIs(t, plan.replaceGeneratedFile(base, path, "backup"), ErrCollision)
				require.NoError(t, os.Mkdir(filepath.Join(base, "backup"), 0o700))
				require.ErrorIs(t, displaceGeneratedFile(base, path, "backup", prior, nil), ErrCollision)
				require.NoFileExists(t, filepath.Join(base, path))
				return
			}
			require.ErrorIs(t, plan.publishReplacement(base), ErrCollision)
			unchanged, err := os.ReadFile(filepath.Join(base, path))
			require.NoError(t, err)
			require.Equal(t, prior, unchanged)
		})
	}
}

func TestReplacementRejectsUnrelatedComponent(t *testing.T) {
	const key = ".atmos/states/evaluation/old/ws-dev/terraform.tfstate"
	base := t.TempDir()
	p, previous, _ := priorCopyFixture(t, base, key)
	control := p
	require.NoError(t, control.ReviewLocalReplacement(base, &previous))
	require.True(t, control.IsReplacingLocalEvaluation())

	original := previous.Originals[0]
	previous.Originals[0].Directory = "other"
	previous.Originals[0].Stack = "dev"
	require.ErrorIs(t, p.ReviewLocalReplacement(base, &previous), ErrCollision)
	previous.Originals[0] = original
	previous.Originals[0].Stack = "other"
	require.ErrorIs(t, p.ReviewLocalReplacement(base, &previous), ErrCollision)
	previous.Originals[0] = original
	p.Targets[0].Key = key
	require.ErrorIs(t, p.ReviewLocalReplacement(base, &previous), ErrCollision)
}

func TestReplacementRejectsInvalidPaths(t *testing.T) {
	_, err := priorLocalStateKey([]byte("{"))
	require.ErrorIs(t, err, ErrCollision)
	_, err = readOptionalReplacementFile(t.TempDir(), "../outside")
	require.ErrorIs(t, err, ErrCollision)
}

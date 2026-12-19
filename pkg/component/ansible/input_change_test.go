package ansible

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func inputFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".atmos"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".atmos", "source-files.json"), []byte(`{"files":["site.yml"]}`), 0o600))
	return root
}

func TestInterruptedInputChange(t *testing.T) {
	for _, replace := range []bool{false, true} {
		for _, installed := range []bool{false, true} {
			for _, edit := range []bool{false, true} {
				checkInterruptedInput(t, replace, installed, edit)
			}
		}
	}
}

func checkInterruptedInput(t *testing.T, replace, installed, edit bool) {
	t.Helper()
	root := inputFixture(t)
	const key = "hosts.ini"
	path := filepath.Join(root, key)
	g := generatedInputs{Files: map[string]string{}}
	if replace {
		require.NoError(t, g.publish(root, map[string][]byte{key: []byte("old")}))
	}
	data := []byte("staged")
	temp, err := stageInput(path, data, func(name string) error {
		g.Pending = &inputChange{Key: key, Digest: inputDigest(data), Temp: filepath.Base(name)}
		return g.save(root)
	})
	require.NoError(t, err)
	checkPrivateInput(t, temp)
	if installed {
		require.NoError(t, os.Rename(temp, path))
	}
	if edit {
		require.NoError(t, os.WriteFile(path, []byte("mine"), 0o600))
	}
	err = generateCheckoutInputs(root, root, &schema.ConfigAndStacksInfo{}, map[string]any{key: "retry"})
	want := "retry"
	if edit {
		require.Error(t, err)
		want = "mine"
	} else {
		require.NoError(t, err)
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(got))
	require.NoFileExists(t, temp)
	checkPrivateInput(t, path)
}

func checkPrivateInput(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	}
}

func TestSecretInputReceipt(t *testing.T) {
	root := inputFixture(t)
	const secret = "synthetic-secret-value"
	const key = "private.txt"
	path := filepath.Join(root, key)
	receipt := filepath.Join(root, generatedReceipt)
	info := &schema.ConfigAndStacksInfo{ComponentVarsSection: map[string]any{"password": secret}}
	plan := map[string]any{key: "{{ .vars.password }}"}
	old := fmt.Sprintf("%x", sha256.Sum256([]byte(secret)))
	require.NoError(t, os.WriteFile(path, []byte(secret), 0o644))
	require.NoError(t, (generatedInputs{Files: map[string]string{key: old}}).save(root))
	var last string
	for range 2 {
		require.NoError(t, generateCheckoutInputs(root, root, info, plan))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, secret, string(data))
		checkPrivateInput(t, path)
		checkPrivateInput(t, receipt)
		require.NoError(t, os.Remove(path))
		raw, err := os.ReadFile(receipt)
		require.NoError(t, err)
		require.NotContains(t, string(raw), secret)
		require.NotContains(t, string(raw), old)
		require.Contains(t, string(raw), inputPrefix)
		require.NotEqual(t, last, string(raw))
		last = string(raw)
	}
}

func TestStageInputReservesBeforeWriting(t *testing.T) {
	root := inputFixture(t)
	stop := errors.New("stop before journal save")
	var staged string
	_, err := stageInput(filepath.Join(root, "hosts.ini"), []byte("synthetic"), func(name string) error {
		staged = name
		data, readErr := os.ReadFile(name)
		require.NoError(t, readErr)
		require.Empty(t, data)
		return stop
	})
	require.ErrorIs(t, err, stop)
	require.NotEmpty(t, staged)
	require.NoFileExists(t, staged)
}

func TestCleanupIntentDoesNotAdoptDestination(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	data := []byte("authored")
	path := filepath.Join(root, key)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	receipt := generatedInputs{
		Files:   map[string]string{},
		Pending: &inputChange{Key: key, Digest: inputDigest(data), Temp: inputTempPrefix + "removed", Cleanup: true},
	}
	require.NoError(t, receipt.save(root))
	require.NoError(t, receipt.recoverChange(root))
	require.Error(t, receipt.checkDestination(path, key))
	require.FileExists(t, path)
}

func TestMissingWritingStageDoesNotAdoptDestination(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	data := []byte("authored")
	require.NoError(t, os.WriteFile(filepath.Join(root, key), data, 0o600))
	writeWritingStageFixture(t, root, inputDigest(data))
	receipt, err := readGeneratedInputs(filepath.Join(root, generatedReceipt))
	require.NoError(t, err)
	require.NoError(t, receipt.recoverChange(root))
	require.Error(t, receipt.checkDestination(filepath.Join(root, key), key), "missing writing stage adopted destination")
}

func TestPartialWritingStageCanBeRetried(t *testing.T) {
	root := inputFixture(t)
	staged := writeWritingStageFixture(t, root, inputDigest([]byte("complete")))
	require.NoError(t, os.WriteFile(staged, []byte("partial"), 0o600))
	receipt, err := readGeneratedInputs(filepath.Join(root, generatedReceipt))
	require.NoError(t, err)
	require.NoError(t, receipt.recoverChange(root), "partial writing stage blocked recovery")
	require.NoFileExists(t, staged)
	require.NoError(t, receipt.publish(root, map[string][]byte{"hosts.ini": []byte("complete")}))
}

func writeWritingStageFixture(t *testing.T, root, digest string) string {
	t.Helper()
	temp := inputTempPrefix + "writing-fixture"
	body := fmt.Sprintf(`{"files":{},"pending":{"key":"hosts.ini","digest":%q,"temp":%q,"writing":true}}`, digest, temp)
	require.NoError(t, os.WriteFile(filepath.Join(root, generatedReceipt), []byte(body), 0o600))
	return filepath.Join(root, temp)
}

func TestInputPublicationPreservesLateEdit(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	receipt := generatedInputs{Files: map[string]string{}}
	err := receipt.installWithPublish(root, key, []byte("generated"), func(staged, destination, previous string, backup func(string) error) error {
		require.NoError(t, os.WriteFile(destination, []byte("authored"), 0o600))
		return publishInput(staged, destination, previous, backup)
	})
	path := filepath.Join(root, key)
	got, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	require.Equal(t, "authored", string(got), "publication replaced a late local edit")
	require.Error(t, err)
}

func TestInputReplacementPreservesDisplacedEdit(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	receipt := generatedInputs{Files: map[string]string{}}
	require.NoError(t, receipt.install(root, key, []byte("old")))
	err := receipt.installWithPublish(root, key, []byte("new"), func(staged, destination, previous string, backup func(string) error) error {
		require.NoError(t, os.WriteFile(destination, []byte("authored"), 0o600))
		return publishInput(staged, destination, previous, backup)
	})
	require.Error(t, err)
	got, err := os.ReadFile(filepath.Join(root, key))
	require.NoError(t, err)
	require.Equal(t, "authored", string(got))
	backups, err := filepath.Glob(filepath.Join(root, inputBackupPrefix+"*", key))
	require.NoError(t, err)
	require.Len(t, backups, 1)
	got, err = os.ReadFile(backups[0])
	require.NoError(t, err)
	require.Equal(t, "authored", string(got))
}

func TestRecoverInputAfterLink(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	data := []byte("generated")
	stage := inputTempPrefix + "linked"
	staged := filepath.Join(root, stage)
	require.NoError(t, os.WriteFile(staged, data, 0o600))
	path := filepath.Join(root, key)
	require.NoError(t, os.Link(staged, path))
	receipt := generatedInputs{
		Files:   map[string]string{},
		Pending: &inputChange{Key: key, Temp: stage, Digest: inputDigest(data)},
	}
	require.NoError(t, receipt.save(root))
	require.NoError(t, receipt.recoverChange(root))
	require.NoFileExists(t, staged)
	require.NoError(t, receipt.checkDestination(path, key))
}

func TestRecoverPublishedAliasAfterLocalEdit(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	staged := filepath.Join(root, inputTempPrefix+"edited")
	path := filepath.Join(root, key)
	require.NoError(t, os.WriteFile(staged, []byte("original"), 0o600))
	require.NoError(t, os.Link(staged, path))
	receipt := generatedInputs{Files: map[string]string{}, Pending: &inputChange{
		Key: key, Temp: filepath.Base(staged), Digest: inputDigest([]byte("original")),
	}}
	require.NoError(t, receipt.save(root))
	require.NoError(t, os.WriteFile(path, []byte("authored"), 0o600))
	require.NoError(t, receipt.recoverChange(root), "edited published alias blocked recovery")
	require.NoFileExists(t, staged)
	require.Error(t, receipt.checkDestination(path, key))
}

func TestRecoverDisplacedInputBeforePublication(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	stage := inputTempPrefix + "next"
	backup := inputBackupPrefix + "saved"
	saved := filepath.Join(root, backup, key)
	require.NoError(t, os.Mkdir(filepath.Dir(saved), 0o700))
	require.NoError(t, os.WriteFile(saved, []byte("previous"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, stage), []byte("next"), 0o600))
	body := fmt.Sprintf(`{"files":{"hosts.ini":%q},"pending":{"key":"hosts.ini","temp":%q,"digest":%q,"backup":%q}}`,
		inputDigest([]byte("previous")), stage, inputDigest([]byte("next")), backup)
	path := filepath.Join(root, generatedReceipt)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	receipt, err := readGeneratedInputs(path)
	require.NoError(t, err)
	require.NoError(t, receipt.recoverChange(root))
	data, err := os.ReadFile(filepath.Join(root, key))
	require.NoError(t, err, "displaced destination was not restored")
	require.Equal(t, "previous", string(data))
}

func TestInputBackupRetentionDoesNotDeleteUncertainFiles(t *testing.T) {
	root := inputFixture(t)
	const key = "hosts.ini"
	receipt := generatedInputs{Files: map[string]string{}}
	require.NoError(t, receipt.install(root, key, []byte("initial")))
	for i := range 4 {
		require.NoError(t, receipt.install(root, key, []byte(fmt.Sprintf("generation-%d", i))))
	}
	err := receipt.install(root, key, []byte("exceeds retained limit"))
	require.Error(t, err, "uncertain backups exceeded the retention limit")
	backups, err := filepath.Glob(filepath.Join(root, inputBackupPrefix+"*", key))
	require.NoError(t, err)
	require.Len(t, backups, 4)
	data, err := os.ReadFile(filepath.Join(root, key))
	require.NoError(t, err)
	require.Equal(t, "generation-3", string(data))
	for _, backup := range backups {
		require.FileExists(t, backup)
	}
	archive := filepath.Join(t.TempDir(), key)
	require.NoError(t, os.Rename(backups[0], archive))
	require.NoError(t, receipt.recoverChange(root))
	require.NoError(t, receipt.install(root, key, []byte("after archival")))
	require.FileExists(t, archive)
}

func TestInputPublicationWithUnsupportedHardLinks(t *testing.T) {
	root := inputFixture(t)
	staged := filepath.Join(root, inputTempPrefix+"fallback")
	path := filepath.Join(root, "hosts.ini")
	require.NoError(t, os.WriteFile(staged, []byte("generated"), 0o600))
	require.NoError(t, linkInputWith(staged, path, func(string, string) error {
		return errors.ErrUnsupported
	}), "unsupported hard links blocked publication")
	require.FileExists(t, path)
	require.NoFileExists(t, staged)
}

func TestUnsupportedHardLinkFallbackKeepsAuthoredDestination(t *testing.T) {
	root := inputFixture(t)
	staged := filepath.Join(root, inputTempPrefix+"fallback")
	path := filepath.Join(root, "hosts.ini")
	require.NoError(t, os.WriteFile(staged, []byte("generated"), 0o600))
	require.NoError(t, os.WriteFile(path, []byte("authored"), 0o600))
	require.Error(t, linkInputWith(staged, path, func(string, string) error {
		return errors.ErrUnsupported
	}))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "authored", string(data))
	require.FileExists(t, staged)
}

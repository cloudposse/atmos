package ansible

import (
	"crypto/sha256"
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
	temp, err := stageInput(path, data)
	require.NoError(t, err)
	checkPrivateInput(t, temp)
	g.Pending = &inputChange{Key: key, Digest: inputDigest(data), Temp: filepath.Base(temp)}
	require.NoError(t, g.save(root))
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

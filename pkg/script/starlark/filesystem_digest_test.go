package starlark

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/script"
)

func hexOf(sum []byte) string { return hex.EncodeToString(sum) }

func TestFSDigestAlgorithms(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// Larger than one io.Copy buffer so streaming is exercised.
	content := bytes.Repeat([]byte("atmos-digest\n"), 40_000)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "data.bin"), content, 0o600))
	md5Sum, sha1Sum, sha256Sum, sha512Sum := md5.Sum(content), sha1.Sum(content), sha256.Sum256(content), sha512.Sum512(content)
	tests := []struct {
		source string
		want   string
	}{
		{`output = fs.digest("data.bin")`, hexOf(sha256Sum[:])},
		{`output = fs.digest("data.bin", "sha256")`, hexOf(sha256Sum[:])},
		{`output = fs.digest("data.bin", algorithm="md5")`, hexOf(md5Sum[:])},
		{`output = fs.digest("data.bin", algorithm="sha1")`, hexOf(sha1Sum[:])},
		{`output = fs.digest("data.bin", algorithm="sha512")`, hexOf(sha512Sum[:])},
		{`output = fs.digest(env["ABS"])`, hexOf(sha256Sum[:])},
	}
	for _, tt := range tests {
		result, err := New().Execute(t.Context(), script.Spec{
			WorkingDirectory: dir, Source: tt.source, Env: map[string]string{"ABS": filepath.Join(dir, "data.bin")},
		})
		require.NoError(t, err, tt.source)
		assert.Equal(t, tt.want, result.Value, tt.source)
	}
}

func TestFSDigestFailures(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "sub"), 0o700))
	run := func(source string) error {
		_, err := New().Execute(t.Context(), script.Spec{WorkingDirectory: dir, Source: source})
		return err
	}

	err := run(`fs.digest("file", "crc32")`)
	require.ErrorIs(t, err, errUtils.ErrFileDigestAlgorithm)
	assert.Contains(t, err.Error(), "crc32")

	err = run(`fs.digest("missing")`)
	require.ErrorIs(t, err, errUtils.ErrFileDigestFailed)
	require.ErrorIs(t, err, os.ErrNotExist)

	err = run(`fs.digest("sub")`)
	require.ErrorIs(t, err, errUtils.ErrFileDigestFailed)
	require.ErrorIs(t, err, errUtils.ErrFileDigestDirectory)

	require.Error(t, run(`fs.digest("")`))
	require.Error(t, run(`fs.digest(42)`))
}

func TestFSDigestHonorsCancellation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o600))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := New().Execute(ctx, script.Spec{WorkingDirectory: dir, Source: `fs.digest("file")`})
	require.ErrorIs(t, err, context.Canceled)
}

func TestContextReaderStopsCopyWhenCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	reader := contextReader{ctx: ctx, r: bytes.NewReader(make([]byte, 1024))}
	buf := make([]byte, 16)
	n, err := reader.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, 16, n)
	cancel()
	_, err = reader.Read(buf)
	require.True(t, errors.Is(err, context.Canceled))
}

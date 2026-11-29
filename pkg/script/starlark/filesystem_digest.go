package starlark

import (
	"context"
	"crypto/md5"  //nolint:gosec // Offered for compatibility with published checksums, not for security.
	"crypto/sha1" //nolint:gosec // Offered for compatibility with published checksums, not for security.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"sort"
	"strings"

	"go.starlark.net/starlark"

	errUtils "github.com/cloudposse/atmos/errors"
)

// digestAlgorithms are the hash functions fs.digest accepts, named like the digest module.
var digestAlgorithms = map[string]func() hash.Hash{
	"md5":    md5.New,
	"sha1":   sha1.New,
	"sha256": sha256.New,
	"sha512": sha512.New,
}

// contextReader fails a read once its context is cancelled, so a long copy stops promptly.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

//nolint:lintroller // Hot-path io.Reader wrapper; perf tracking per Read would dominate the copy.
func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// digestFile implements fs.digest(path, algorithm="sha256"): it streams the file through the hash
// and returns the lowercase hex digest, never holding the whole file in memory.
func (s *session) digestFile(t *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var path string
	algorithm := "sha256"
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "path", &path, "algorithm?", &algorithm); err != nil {
		return nil, err
	}
	newHash, ok := digestAlgorithms[algorithm]
	if !ok {
		return nil, withHint(
			fail(errUtils.ErrFileDigestAlgorithm, "fs.digest: unknown algorithm %q", algorithm),
			"Valid algorithms: "+strings.Join(digestAlgorithmNames(), ", ")+".",
		)
	}
	if path == "" {
		return nil, invalidArg("fs.digest: path must not be empty")
	}
	ctx := threadContext(t)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sum, err := hashFile(ctx, s.filesystemPath(t, path), newHash())
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, failWith(errUtils.ErrFileDigestFailed, err, "fs.digest: cannot hash %s: %s", path, err)
	}
	return starlark.String(sum), nil
}

func hashFile(ctx context.Context, path string, h hash.Hash) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", &os.PathError{Op: "read", Path: path, Err: errUtils.ErrFileDigestDirectory}
	}
	if _, err := io.Copy(h, contextReader{ctx: ctx, r: file}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func digestAlgorithmNames() []string {
	names := make([]string, 0, len(digestAlgorithms))
	for name := range digestAlgorithms {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

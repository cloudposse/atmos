package pro

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/ui"
)

// Git index modes of the entries the commit API can write: a regular file and an executable file.
const (
	regularFileMode    = "100644"
	executableFileMode = "100755"
)

// Base and bit size for parsing an object size from `git cat-file --batch`.
const (
	objectSizeBase = 10
	objectSizeBits = 64
)

// stagedEntry is a path's entry in the git index.
type stagedEntry struct {
	mode   string
	object string
}

// stagedBlob is a blob read from the object database. Contents are nil when the blob was larger than the read limit.
type stagedBlob struct {
	size     int64
	contents []byte
}

// collectStagedContents reads each staged file from the git index and base64-encodes it. Paths are relative to the
// repository root, as git reports them, and are sent unchanged. Reading the index, not the working tree, commits
// exactly what was staged: an unstaged edit, a type change made after staging, or a symlinked parent directory cannot
// change what is uploaded, and nothing outside the repository is read. Entries that are not regular files (symlinks,
// submodules) and files larger than 2 MiB are skipped with a warning.
func collectStagedContents(paths []string) ([]dtos.CommitFileAddition, error) {
	result := make([]dtos.CommitFileAddition, 0, len(paths))
	if len(paths) == 0 {
		return result, nil
	}

	entries, err := stagedEntries(paths)
	if err != nil {
		return nil, fmt.Errorf("%w: read the index: %w", errUtils.ErrFailedToDetectChanges, err)
	}

	regular := make([]string, 0, len(paths))
	objects := make([]string, 0, len(paths))
	for _, p := range paths {
		entry, ok := entries[p]
		if !ok {
			return nil, fmt.Errorf("%w: %s is not in the index", errUtils.ErrFailedToDetectChanges, p)
		}
		if entry.mode != regularFileMode && entry.mode != executableFileMode {
			ui.Warning(fmt.Sprintf("Skipping %s: only regular files can be committed (not a symlink or submodule)", p))
			continue
		}
		regular = append(regular, p)
		objects = append(objects, entry.object)
	}

	blobs, err := readBlobs(objects, maxFileSizeBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: read staged contents: %w", errUtils.ErrFailedToDetectChanges, err)
	}

	for i, p := range regular {
		if blobs[i].contents == nil {
			ui.Warning(fmt.Sprintf("Skipping %s: file size %d bytes exceeds 2 MiB limit", p, blobs[i].size))
			continue
		}
		result = append(result, dtos.CommitFileAddition{
			Path:     p,
			Contents: base64.StdEncoding.EncodeToString(blobs[i].contents),
		})
	}

	return result, nil
}

// stagedEntries returns the stage-0 index entries of the repository-relative paths, keyed by path. Paths are matched
// literally from the repository root, so the current directory and glob characters in names do not matter.
func stagedEntries(paths []string) (map[string]stagedEntry, error) {
	args := []string{"ls-files", "--stage", "-z", "--full-name", "--"}
	for _, p := range paths {
		args = append(args, ":(top,literal)"+p)
	}
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return nil, err
	}
	return parseStagedEntries(string(out)), nil
}

// parseStagedEntries parses `git ls-files --stage -z` output: `<mode> <object> <stage>\t<path>` records separated by
// NUL. Only stage 0 is kept; other stages are unresolved merge conflicts, which cannot be committed.
func parseStagedEntries(out string) map[string]stagedEntry {
	entries := make(map[string]stagedEntry)
	for _, record := range strings.Split(out, "\x00") {
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 || fields[2] != "0" {
			continue
		}
		entries[path] = stagedEntry{mode: fields[0], object: fields[1]}
	}
	return entries
}

// readBlobs reads the given objects with one `git cat-file --batch` call, in order. A blob larger than limit is
// skipped while streaming and returned with nil contents, so a large staged file is never held in memory.
func readBlobs(objects []string, limit int64) ([]stagedBlob, error) {
	if len(objects) == 0 {
		return nil, nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(objects, "\n") + "\n")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	blobs, readErr := parseBatch(bufio.NewReader(stdout), len(objects), limit)
	// Drain the rest so git can exit, then report the first error.
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, waitErr
	}
	return blobs, nil
}

// parseBatch reads count `git cat-file --batch` records: a `<object> <type> <size>` header, the contents and a newline.
func parseBatch(r *bufio.Reader, count int, limit int64) ([]stagedBlob, error) {
	blobs := make([]stagedBlob, 0, count)
	for range count {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("read object header: %w", err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" {
			return nil, fmt.Errorf("%w: unexpected object %q", errUtils.ErrFailedToDetectChanges, strings.TrimSpace(header))
		}
		size, err := strconv.ParseInt(fields[2], objectSizeBase, objectSizeBits)
		if err != nil {
			return nil, fmt.Errorf("parse object size %q: %w", fields[2], err)
		}
		blob := stagedBlob{size: size}
		if size > limit {
			if _, err := io.CopyN(io.Discard, r, size+1); err != nil {
				return nil, fmt.Errorf("skip object contents: %w", err)
			}
		} else {
			buf := make([]byte, size+1)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, fmt.Errorf("read object contents: %w", err)
			}
			blob.contents = bytes.Clone(buf[:size])
		}
		blobs = append(blobs, blob)
	}
	return blobs, nil
}

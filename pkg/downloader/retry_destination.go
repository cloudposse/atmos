package downloader

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// destinationSnapshot records what a download's destination held before the first attempt, so a
// retry can remove exactly what the failed attempt wrote and nothing else.
//
// A destination that did not exist belongs entirely to the download and is removed. An empty
// directory that already existed (such as a staging directory created by the caller) is emptied
// again. A file, or a directory that already held entries, is never retried into (see
// holdsCallerContent): a failed attempt can overwrite part of it, and no reset can restore it.
type destinationSnapshot struct {
	path    string
	existed bool
	// isDir is true when path was an existing directory.
	isDir bool
	// populated is true when path was an existing directory that already held entries.
	populated bool
}

// snapshotDestination records the current state of path.
func snapshotDestination(path string) (destinationSnapshot, error) {
	snapshot := destinationSnapshot{path: path}
	// The path is the download destination Atmos chose, not user-controlled input.
	info, err := os.Lstat(path) //nolint:gosec // Stat of the download destination passed by Atmos.
	if errors.Is(err, fs.ErrNotExist) {
		return snapshot, nil
	}
	if err != nil {
		return snapshot, err
	}
	snapshot.existed = true
	if !info.IsDir() {
		return snapshot, nil
	}
	snapshot.isDir = true
	entries, err := os.ReadDir(path)
	if err != nil {
		return snapshot, err
	}
	snapshot.populated = len(entries) > 0
	return snapshot, nil
}

// holdsCallerContent reports whether the destination held content before the download: a file,
// or a directory with entries. A failed attempt can overwrite part of that content, and reset
// cannot restore it, so a retry could return the caller's leftovers mixed with a new download as
// a success. Such a download is not retried.
func (s *destinationSnapshot) holdsCallerContent() bool {
	return s.existed && (!s.isDir || s.populated)
}

// reset removes what a failed attempt wrote to the destination, returning it to its snapshot.
func (s *destinationSnapshot) reset() error {
	if !s.existed {
		return os.RemoveAll(s.path)
	}
	if !s.isDir {
		return nil
	}
	entries, err := os.ReadDir(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// The directory was empty before the first attempt, so everything in it is partial output.
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(s.path, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

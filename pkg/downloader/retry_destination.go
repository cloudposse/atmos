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
// A destination that did not exist belongs entirely to the download and is removed. In a
// directory that already existed (such as a staging directory created by the caller), only the
// entries the failed attempt added are removed; entries that were there before are left alone.
// A file that already existed is never deleted, because the download did not create it; such a
// download runs once (see existingFile).
type destinationSnapshot struct {
	path    string
	existed bool
	// entries holds the names already present when path was an existing directory, else nil.
	entries map[string]struct{}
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
	entries, err := os.ReadDir(path)
	if err != nil {
		return snapshot, err
	}
	snapshot.entries = make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		snapshot.entries[entry.Name()] = struct{}{}
	}
	return snapshot, nil
}

// existingFile reports whether the destination was a file before the download. A failed attempt
// can overwrite part of it, and reset cannot restore the original, so the download is not retried.
func (s *destinationSnapshot) existingFile() bool {
	return s.existed && s.entries == nil
}

// reset removes what a failed attempt wrote to the destination, returning it to its snapshot.
func (s *destinationSnapshot) reset() error {
	if !s.existed {
		return os.RemoveAll(s.path)
	}
	if s.entries == nil {
		return nil
	}
	entries, err := os.ReadDir(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if _, kept := s.entries[entry.Name()]; kept {
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.path, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

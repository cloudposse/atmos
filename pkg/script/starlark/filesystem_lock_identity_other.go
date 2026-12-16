//go:build !unix && !windows

package starlark

// lockFileIdentity falls back to the canonical path where the platform exposes no file
// identity: locks are then ordered and deduplicated by path name, and hard links are not merged.
func lockFileIdentity(path string) (lockFileID, error) {
	return lockFileID{path: path}, nil
}

//go:build !unix

package script

import "os"

// noFollowFlag is zero where the platform has no O_NOFOLLOW; the Lstat checks still refuse links.
const noFollowFlag = 0

// nonBlockFlag is zero where the platform has no O_NONBLOCK for files.
const nonBlockFlag = 0

// requireRegularInput is false where the platform has no FIFOs that block an open, so a
// stdin_file keeps its earlier checks there.
const requireRegularInput = false

// chmodOpened sets the permissions by path on platforms such as Windows, where a descriptor opened
// read-only cannot change file attributes. The caller has just confirmed that path names the
// opened file, and on Windows the change only toggles the read-only attribute.
func chmodOpened(_ *os.File, path string, mode os.FileMode) error {
	return os.Chmod(path, mode)
}

// setBlocking has nothing to restore where the file was not opened non-blocking.
func setBlocking(*os.File) error {
	return nil
}

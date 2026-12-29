//go:build !windows

package terraform

import "os"

const otherPermissions = 0o077

func createPrivate(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFile)
}

func isPrivate(_ *os.File, st os.FileInfo) bool { return st.Mode().Perm()&otherPermissions == 0 }

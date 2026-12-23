package terraform

import (
	"os"

	"github.com/cloudposse/atmos/internal/privatefile"
)

func createPrivate(root *os.Root, name string) (*os.File, error) {
	return privatefile.Open(root, name, false)
}

func isPrivate(file *os.File, _ os.FileInfo) bool { return privatefile.Verify(file) == nil }

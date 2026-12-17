//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package toolchain

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func linkExposureBinary(source, directory *os.File, name string) error {
	parent, err := os.OpenRoot(filepath.Dir(source.Name()))
	if err != nil {
		return err
	}
	defer parent.Close()
	from, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer from.Close()
	return unix.Linkat(int(from.Fd()), filepath.Base(source.Name()), int(directory.Fd()), name, 0)
}

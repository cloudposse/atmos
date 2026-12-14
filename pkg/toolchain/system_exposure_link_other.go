//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package toolchain

import (
	"errors"
	"os"
)

func linkExposureBinary(_, _ *os.File, _ string) error {
	return errors.ErrUnsupported
}

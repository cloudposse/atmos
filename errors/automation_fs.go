package errors

import "errors"

// ErrFileDigestDirectory identifies an fs.digest path that names a directory instead of a file.
var ErrFileDigestDirectory = errors.New("path is a directory, not a file")

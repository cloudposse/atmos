// Package privatefile protects files that must be accessible only to their owner.
// On Windows, Open installs a protected ACL before any content is written.
// Verify checks an existing handle without changing permissions.
package privatefile

import "errors"

// ErrAccess indicates an unsafe owner, link or access control list.
var ErrAccess = errors.New("unsafe file access")

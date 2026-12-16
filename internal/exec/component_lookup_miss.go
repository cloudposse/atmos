package exec

import (
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// componentLookupMissError reports that a stack manifest does not define the requested
// component (or its component type). It keeps the descriptive message and matches
// ErrInvalidComponent, so callers that probe several component types can tell a lookup
// miss from a real processing failure.
type componentLookupMissError struct {
	msg string
}

// Error returns the descriptive message.
func (e componentLookupMissError) Error() string {
	defer perf.Track(nil, "exec.componentLookupMissError.Error")()

	return e.msg
}

// Is reports whether target is ErrInvalidComponent.
func (e componentLookupMissError) Is(target error) bool {
	defer perf.Track(nil, "exec.componentLookupMissError.Is")()

	return target == errUtils.ErrInvalidComponent
}

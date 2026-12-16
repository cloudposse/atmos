package exec

import (
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
)

// The deferred merge removes the keys that hold an UnsetMarker returned during resolution.
var _ m.RemovalMarker = UnsetMarker{}

// RemovesKey reports whether the marker deletes the key or list item that holds it.
func (marker UnsetMarker) RemovesKey() bool {
	defer perf.Track(nil, "exec.UnsetMarker.RemovesKey")()

	return marker.IsUnset
}

package version

import "github.com/cloudposse/atmos/pkg/perf"

// HostCapabilities describes the executing binary, independent of its version
// string, the latest available release, or the image used by a container.
func HostCapabilities() map[string]bool {
	defer perf.Track(nil, "version.HostCapabilities")()

	return map[string]bool{
		"container.managed_network": true,
		"emulator.private_ports":    true, // An explicit empty ports list disables driver defaults.
		"ci.atlantis":               true,
		"http.follow_redirects":     true,
	}
}

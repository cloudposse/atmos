// Package cachepaths holds the locations of the Terraform registry cache under
// the Atmos XDG cache root (~/.cache/atmos), and resolves the configured
// registry cache root.
//
// It depends only on the small homedir, perf, and xdg packages so that pkg/ci/cache
// can exclude the proxy certificate directory from CI cache archives without
// importing the registry cache package (pkg/terraform/cache), which pulls in
// the downloader, proxy, and registry mirrors. pkg/terraform/cache defines its
// own directory constants as aliases of the ones here and resolves its root
// with RegistryRoot, so each name and the location rules live in exactly one
// place.
package cachepaths

import (
	"path/filepath"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	// RegistrySubdir is the registry cache root relative to the Atmos XDG cache
	// root. Cached provider and module artifacts live here and are meant to be
	// persisted by the CI cache.
	RegistrySubdir = "terraform/registry"

	// TLSDirName is the directory under the registry cache root that holds the
	// proxy certificate, its private key, and the generated trust bundle.
	TLSDirName = "tls"

	// TLSSubdir is the proxy certificate directory relative to the Atmos XDG
	// cache root. It is machine-local and is never stored in the CI cache.
	TLSSubdir = RegistrySubdir + "/" + TLSDirName
)

// RegistryRoot resolves the registry cache root without creating it: the
// configured location (components.terraform.cache.location, with a leading ~
// expanded) when set, else terraform/registry under the Atmos XDG cache
// directory.
func RegistryRoot(location string) (string, error) {
	defer perf.Track(nil, "cachepaths.RegistryRoot")()

	if location != "" {
		return homedir.Expand(location)
	}
	return xdg.LookupXDGCacheDir(RegistrySubdir), nil
}

// TLSDir returns the proxy certificate directory under a registry cache root.
func TLSDir(registryRoot string) string {
	defer perf.Track(nil, "cachepaths.TLSDir")()

	return filepath.Join(registryRoot, TLSDirName)
}

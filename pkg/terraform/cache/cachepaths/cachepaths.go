// Package cachepaths holds the locations of the Terraform registry cache under
// the Atmos XDG cache root (~/.cache/atmos).
//
// It has no dependencies so that pkg/ci/cache can exclude the proxy certificate
// directory from CI cache archives without importing the registry cache package
// (pkg/terraform/cache), which pulls in the downloader, proxy, and registry
// mirrors. pkg/terraform/cache defines its own directory constants as aliases of
// the ones here, so each name is spelled out in exactly one place.
package cachepaths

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

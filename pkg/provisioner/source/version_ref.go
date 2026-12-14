package source

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/vendor"
)

// nonGitHostSuffixes are hosts that go-getter routes to object-store getters even without a scheme.
var nonGitHostSuffixes = []string{"amazonaws.com", "googleapis.com"}

// usesGitRef reports whether a source URI is fetched with Git, so that a separately declared
// `version` can be appended as `?ref=<version>`. Object stores (S3, GCS), OCI registries, plain
// HTTP downloads such as archives and release assets, and local paths have no Git ref: appending
// one changes the requested object or path instead of selecting a version.
//
// Scheme-less sources that are not recognizably object-store or local (for example
// `github.com/org/repo` or a GitHub Enterprise host) keep the Git behavior.
func usesGitRef(uri string) bool {
	if forced, _, found := strings.Cut(uri, "::"); found && !strings.Contains(forced, "/") {
		return strings.EqualFold(forced, "git")
	}

	if scheme, _, found := strings.Cut(uri, "://"); found {
		scheme = strings.ToLower(scheme)
		switch {
		case scheme == "git" || scheme == "ssh" || strings.HasPrefix(scheme, "git+"):
			return true
		case scheme == "http" || scheme == "https":
			return vendor.IsGitURI(uri) && !vendor.IsNonGitHTTPURI(uri)
		default:
			// Object stores (s3://, gs://), OCI registries (oci://), and file:// URIs.
			return false
		}
	}

	if vendor.IsLocalPath(uri) {
		return false
	}

	host, _, _ := strings.Cut(uri, "/")
	host = strings.ToLower(host)
	for _, suffix := range nonGitHostSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}

	// Archive downloads are fetched over HTTP even without an explicit scheme.
	return !vendor.IsNonGitHTTPURI("https://" + uri)
}

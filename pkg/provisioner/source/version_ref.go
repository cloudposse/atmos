package source

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/vendor"
)

// urlSchemeSeparator separates a URL scheme from the rest of the source URI.
const urlSchemeSeparator = "://"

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

	if scheme, _, found := strings.Cut(uri, urlSchemeSeparator); found {
		return schemeUsesGitRef(strings.ToLower(scheme), uri)
	}

	if vendor.IsLocalPath(uri) || isObjectStoreHost(uri) {
		return false
	}

	// Archive downloads are fetched over HTTP even without an explicit scheme.
	return isGitRepoPath(uri) || !vendor.IsNonGitHTTPURI("https://"+uri)
}

// schemeUsesGitRef decides Git-ref support for a URI that carries an explicit scheme.
func schemeUsesGitRef(scheme, uri string) bool {
	switch {
	case scheme == "git" || scheme == "ssh" || strings.HasPrefix(scheme, "git+"):
		return true
	case scheme == "http" || scheme == "https":
		return vendor.IsGitURI(uri) && (isGitRepoPath(uri) || !vendor.IsNonGitHTTPURI(uri))
	default:
		// Object stores (s3://, gs://), OCI registries (oci://), and file:// URIs.
		return false
	}
}

// isObjectStoreHost reports whether a scheme-less URI points at a host that go-getter routes to an
// object-store getter.
func isObjectStoreHost(uri string) bool {
	host, _, _ := strings.Cut(uri, "/")
	host = strings.ToLower(host)
	for _, suffix := range nonGitHostSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

// isGitRepoPath reports whether the URI path names a `.git` repository. Such a path stays a Git
// source even when the repository name contains an archive-like substring (for example
// `repo.tar-tools.git`).
func isGitRepoPath(uri string) bool {
	path, _, _ := strings.Cut(uri, "?")
	// Drop the go-getter subdirectory (`repo.git//modules/vpc`) so only the repository path is checked.
	// The scheme separator `://` is skipped before looking for the subdirectory marker.
	rest := path
	prefix := ""
	if idx := strings.Index(path, urlSchemeSeparator); idx >= 0 {
		prefix = path[:idx+len(urlSchemeSeparator)]
		rest = path[idx+len(urlSchemeSeparator):]
	}
	repo, _, _ := strings.Cut(rest, "//")
	return strings.HasSuffix(strings.ToLower(prefix+repo), ".git")
}

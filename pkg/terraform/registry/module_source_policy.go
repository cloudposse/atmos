package registry

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	getter "github.com/hashicorp/go-getter"

	errUtils "github.com/cloudposse/atmos/errors"
)

// sourceKeyLen is the size of the per-mirror key that signs _source URLs.
const sourceKeyLen = 32

// sourceSigSeparator joins the encoded source and its signature inside the single
// _source path segment. The base64url alphabet has no '.', so the split is unambiguous.
const sourceSigSeparator = "."

// sourceSigContext prefixes the signed message so the key is used for one purpose only.
const sourceSigContext = "atmos-registry-cache-module-source\x00"

// forcedGetterRegexp matches go-getter's forced-getter prefix (e.g. "git::").
var forcedGetterRegexp = regexp.MustCompile(`^([A-Za-z0-9]+)::(.+)$`)

// sourceDetectors normalizes shorthand sources (github.com/org/repo, git@host:org/repo,
// bucket.s3.amazonaws.com/key) into their explicit forms. Detectors that make network
// calls (BitBucket) or have no registered getter (GCS) are left out; such sources are
// not served by the cache and Terraform fetches them directly.
var sourceDetectors = []getter.Detector{
	new(getter.GitHubDetector),
	new(getter.GitLabDetector),
	new(getter.GitDetector),
	new(getter.S3Detector),
}

// newSourceKey returns a fresh random key for signing _source URLs.
func newSourceKey() []byte {
	key := make([]byte, sourceKeyLen)
	// crypto/rand.Read never returns an error on supported platforms.
	_, _ = rand.Read(key)
	return key
}

// signSource returns the signature of a base source under key.
func signSource(key []byte, base string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(sourceSigContext))
	mac.Write([]byte(base))
	return mac.Sum(nil)
}

// sourceSegment builds the _source path segment for base: the base64url source and its
// base64url signature joined by sourceSigSeparator.
func (m *ModuleMirror) sourceSegment(base string) string {
	sig := base64.RawURLEncoding.EncodeToString(signSource(m.sourceKey, base))
	return encodeModuleSource(base) + sourceSigSeparator + sig
}

// verifySourceSegment decodes a _source path segment and checks that this mirror
// issued it. Only URLs minted by serveDownloadResolution during the current run verify.
func (m *ModuleMirror) verifySourceSegment(segment string) (string, error) {
	encoded, sigPart, ok := strings.Cut(segment, sourceSigSeparator)
	if !ok || strings.Contains(sigPart, sourceSigSeparator) {
		return "", sourceRejected(errUtils.ErrModuleSourceNotIssued)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return "", sourceRejected(errUtils.ErrModuleSourceNotIssued)
	}
	base, err := decodeModuleSource(encoded)
	if err != nil {
		return "", sourceRejected(err)
	}
	if !hmac.Equal(sig, signSource(m.sourceKey, base)) {
		return "", sourceRejected(errUtils.ErrModuleSourceNotIssued)
	}
	if !moduleSourceAllowed(base) {
		return "", sourceRejected(errUtils.ErrModuleSourceNotSupported)
	}
	return base, nil
}

// sourceRejected marks a _source error so the proxy answers 403 instead of 502.
func sourceRejected(reason error) error {
	return fmt.Errorf("%w: %w", errUtils.ErrRegistryCacheRequestRejected, reason)
}

// moduleSourceAllowed reports whether the cache may fetch base on Terraform's behalf.
// The check runs on the detected (normalized) form, so shorthand and forced forms are
// judged by the getter and scheme go-getter would actually use. Remote sources are
// allowed: https archives, git over https or ssh, hg over https, s3, and oci. Local
// paths and file:// sources, in any form, are not.
func moduleSourceAllowed(base string) bool {
	detected, err := getter.Detect(base, "", sourceDetectors)
	if err != nil {
		return false
	}

	forced, rest := "", detected
	if ms := forcedGetterRegexp.FindStringSubmatch(detected); ms != nil {
		forced, rest = strings.ToLower(ms[1]), ms[2]
	}

	u, err := url.Parse(rest)
	if err != nil || u.Host == "" {
		return false
	}
	return slices.Contains(allowedSourceSchemes[forced], strings.ToLower(u.Scheme))
}

// allowedSourceSchemes lists, per forced getter ("" when none), the URL schemes the
// cache fetches.
var allowedSourceSchemes = map[string][]string{
	"":    {"https", "s3", "oci"},
	"git": {"https", "ssh"},
	"hg":  {"https"},
	"s3":  {"https"},
}

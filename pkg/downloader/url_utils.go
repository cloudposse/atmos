package downloader

import (
	"fmt"
	"net/url"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// MaskedSecret is used internally for credential masking.
// We use "REDACTED" instead of "***" because url.UserPassword() would URL-encode.
// "***" as "%2A%2A%2A", making URLs harder to read.
// We post-process the output to replace "REDACTED" with "***" for traditional credential masking appearance.
const MaskedSecret = "REDACTED"

func maskBasicAuth(rawURL string) (string, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errUtils.ErrParseURL, err)
	}

	if parsedURL.User != nil {
		// Always mask the entire userinfo section uniformly.
		// This prevents information leakage about whether a password exists.
		parsedURL.User = url.User(MaskedSecret)
	}

	result := parsedURL.String()

	// Post-process: Replace REDACTED with *** for cleaner output.
	// This avoids URL encoding issues while providing traditional credential masking.
	result = strings.ReplaceAll(result, "REDACTED", "***")

	return result, nil
}

// forcedGetterSeparator separates a go-getter forced getter (e.g. "git") from the URL it applies to.
const forcedGetterSeparator = "::"

// sshScheme is the URL scheme whose user name selects the remote account rather than carrying a secret.
const sshScheme = "ssh"

// StripURLCredentials returns rawURL without the credentials in its userinfo, so the result can be
// stored on disk or used as a cache key. A go-getter forced-getter prefix (e.g. "git::") and the query
// string are kept. For ssh URLs the user name (e.g. "git") is kept and only a password is removed.
// Values that do not parse as a URL with userinfo, such as scp-like "git@host:org/repo" sources, are
// returned unchanged.
func StripURLCredentials(rawURL string) string {
	defer perf.Track(nil, "downloader.StripURLCredentials")()

	prefix, rest := splitForcedGetter(rawURL)
	parsed, err := url.Parse(rest)
	if err != nil || parsed.User == nil {
		return rawURL
	}

	if strings.EqualFold(parsed.Scheme, sshScheme) {
		if _, hasPassword := parsed.User.Password(); !hasPassword {
			return rawURL
		}
		parsed.User = url.User(parsed.User.Username())
	} else {
		parsed.User = nil
	}

	return prefix + parsed.String()
}

// splitForcedGetter splits a go-getter forced-getter prefix ("git::") from the rest of the source.
// The returned prefix includes the separator, so prefix+rest always equals src.
func splitForcedGetter(src string) (string, string) {
	idx := strings.Index(src, forcedGetterSeparator)
	if idx <= 0 {
		return "", src
	}
	for _, r := range src[:idx] {
		if !isASCIIAlphanumeric(r) {
			return "", src
		}
	}
	end := idx + len(forcedGetterSeparator)
	return src[:end], src[end:]
}

// isASCIIAlphanumeric reports whether r is an ASCII letter or digit, the characters go-getter allows
// in a forced getter name.
func isASCIIAlphanumeric(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

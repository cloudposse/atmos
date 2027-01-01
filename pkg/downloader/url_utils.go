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

// sshKeyQueryParam is the go-getter query parameter that carries a private SSH key.
const sshKeyQueryParam = "sshkey"

// isSSHScheme reports whether scheme is one of the URL schemes git connects over SSH with, whose user name
// selects the remote account rather than carrying a secret.
func isSSHScheme(scheme string) bool {
	switch strings.ToLower(scheme) {
	case "ssh", "git+ssh", "ssh+git":
		return true
	}
	return false
}

// StripURLCredentials returns rawURL without its credentials, so the result can be stored on disk or used
// as a cache key: the userinfo and the go-getter "sshkey" query parameter are removed. A go-getter
// forced-getter prefix (e.g. "git::") and the rest of the query string are kept. For ssh URLs
// (ssh://, git+ssh://, ssh+git://) the user name (e.g. "git") is kept and only a password is removed.
// Values that do not parse as a URL, such as scp-like "git@host:org/repo" sources, are returned unchanged.
func StripURLCredentials(rawURL string) string {
	defer perf.Track(nil, "downloader.StripURLCredentials")()

	prefix, rest := splitForcedGetter(rawURL)
	parsed, err := url.Parse(rest)
	if err != nil {
		return rawURL
	}

	changed := stripUserinfoSecret(parsed)
	if query := removeQueryParam(parsed.RawQuery, sshKeyQueryParam); query != parsed.RawQuery {
		parsed.RawQuery = query
		changed = true
	}
	if !changed {
		return rawURL
	}
	return prefix + parsed.String()
}

// removeQueryParam returns rawQuery without the parameters called name. The other parameters keep their order
// and encoding, so the result equals the same query written without name.
func removeQueryParam(rawQuery, name string) string {
	params := strings.Split(rawQuery, "&")
	kept := make([]string, 0, len(params))
	for _, param := range params {
		key, _, _ := strings.Cut(param, "=")
		if decoded, err := url.QueryUnescape(key); err == nil && decoded == name {
			continue
		}
		kept = append(kept, param)
	}
	return strings.Join(kept, "&")
}

// stripUserinfoSecret removes the secret part of the userinfo of parsed and reports whether it changed:
// the whole userinfo, or for ssh URLs only the password.
func stripUserinfoSecret(parsed *url.URL) bool {
	if parsed.User == nil {
		return false
	}
	if !isSSHScheme(parsed.Scheme) {
		parsed.User = nil
		return true
	}
	if _, hasPassword := parsed.User.Password(); !hasPassword {
		return false
	}
	parsed.User = url.User(parsed.User.Username())
	return true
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

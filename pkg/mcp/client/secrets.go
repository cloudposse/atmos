package client

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
)

// envReferencePattern matches a value that only references an environment variable, such as
// `${GITHUB_TOKEN}` or `$GITHUB_TOKEN`, optionally after an auth scheme such as `Bearer`.
// Such a value carries no secret itself, so it is never reported.
var envReferencePattern = regexp.MustCompile(`^\s*(?:[A-Za-z]+\s+)?\$\{?[A-Za-z_][A-Za-z0-9_]*\}?\s*$`)

// sensitiveNameParts are substrings of env var and header names that usually hold credentials.
var sensitiveNameParts = []string{
	"TOKEN", "SECRET", "PASSWORD", "PASSWD", "API_KEY", "APIKEY", "API-KEY",
	"PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL", "AUTHORIZATION", "COOKIE",
}

// ClearTextSecrets lists the env and header values in config that look like secrets
// written in clear text, as "<server> env KEY" or "<server> header Name", sorted.
// A value looks like a secret when it matches a registered secret or a known secret
// pattern, or when its name suggests a credential (for example API_KEY or Authorization).
// Empty values and plain environment variable references are never reported.
func ClearTextSecrets(config *MCPJSONConfig) []string {
	defer perf.Track(nil, "mcp.client.ClearTextSecrets")()

	if config == nil {
		return nil
	}
	var found []string
	for name, server := range config.MCPServers {
		found = append(found, secretEntries(name, "env", server.Env)...)
		found = append(found, secretEntries(name, "header", server.Headers)...)
	}
	sort.Strings(found)
	return found
}

// secretEntries returns the entries of values that look like clear-text secrets.
func secretEntries(server, kind string, values map[string]string) []string {
	var found []string
	for key, value := range values {
		if looksLikeClearTextSecret(key, value) {
			found = append(found, fmt.Sprintf("%s %s %s", server, kind, key))
		}
	}
	return found
}

// looksLikeClearTextSecret reports whether value, stored under key, looks like a secret.
func looksLikeClearTextSecret(key, value string) bool {
	if strings.TrimSpace(value) == "" || envReferencePattern.MatchString(value) {
		return false
	}
	// MatchesSecret ignores --mask=false: display masking being off must not hide a secret
	// that is about to be written to a client config file.
	if iolib.MatchesSecret(value) {
		return true
	}
	return hasSensitiveName(key)
}

// hasSensitiveName reports whether an env var or header name suggests a credential.
func hasSensitiveName(key string) bool {
	upper := strings.ToUpper(key)
	for _, part := range sensitiveNameParts {
		if strings.Contains(upper, part) {
			return true
		}
	}
	return false
}

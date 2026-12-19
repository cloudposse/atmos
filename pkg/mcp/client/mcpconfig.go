// Package client provides MCP client infrastructure for external server management.

package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	envpkg "github.com/cloudposse/atmos/pkg/env"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// MCPJSONConfig represents the .mcp.json file format used by Claude Code and IDEs; TOML tags support Codex CLI.
type MCPJSONConfig struct {
	MCPServers map[string]MCPJSONServer `json:"mcpServers" toml:"mcp_servers"`
}

// MCPJSONServer represents a single MCP server entry in .mcp.json.
type MCPJSONServer struct {
	Type    string            `json:"type,omitempty" toml:"-"`
	URL     string            `json:"url,omitempty" toml:"url,omitempty"`
	Command string            `json:"command,omitempty" toml:"command,omitempty"`
	Args    []string          `json:"args,omitempty" toml:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty" toml:"env,omitempty"`
	Headers map[string]string `json:"headers,omitempty" toml:"http_headers,omitempty"`
	Cwd     string            `json:"cwd,omitempty" toml:"cwd,omitempty"`
}

// BuildMCPJSONEntry creates a .mcp.json entry for a server.
// Servers with identity are wrapped with 'atmos auth exec' for credential injection.
// If toolchainPATH is non-empty, it is prepended to the server's PATH env var.
func BuildMCPJSONEntry(serverCfg *schema.MCPServerConfig, toolchainPATH string) MCPJSONServer {
	if serverCfg.TransportType() == schema.MCPTransportHTTP {
		return MCPJSONServer{
			Type:    schema.MCPTransportHTTP,
			URL:     serverCfg.URL,
			Headers: copyStringMap(serverCfg.Headers),
		}
	}

	env := copyEnv(serverCfg.Env)

	// Inject toolchain PATH so the CLI tool's MCP subprocess can find uvx/npx.
	if toolchainPATH != "" {
		injectToolchainPATH(env, toolchainPATH)
	}

	if serverCfg.Identity != "" {
		// Wrap with atmos auth exec for credential injection.
		args := []string{"auth", "exec", "-i", serverCfg.Identity, "--", serverCfg.Command}
		args = append(args, serverCfg.Args...)
		return MCPJSONServer{
			Command: "atmos",
			Args:    args,
			Env:     env,
			Cwd:     serverCfg.Cwd,
		}
	}

	// No auth — use command directly.
	return MCPJSONServer{
		Command: serverCfg.Command,
		Args:    serverCfg.Args,
		Env:     env,
		Cwd:     serverCfg.Cwd,
	}
}

// GenerateMCPConfig builds a MCPJSONConfig from the given servers.
// ToolchainPATH is injected into each server's env if non-empty.
func GenerateMCPConfig(servers map[string]schema.MCPServerConfig, toolchainPATH string) *MCPJSONConfig {
	config := &MCPJSONConfig{
		MCPServers: make(map[string]MCPJSONServer, len(servers)),
	}
	for name, serverCfg := range servers {
		config.MCPServers[name] = BuildMCPJSONEntry(&serverCfg, toolchainPATH)
	}
	return config
}

// WriteMCPConfigToTempFile generates an MCP config and writes it to a temp file.
// Returns the file path. Caller must clean up the file when done.
//
// Each invocation gets a unique path via os.CreateTemp's `*` pattern
// substitution. Earlier versions used a fixed path
// (os.TempDir()/atmos-mcp-config.json) which raced when two concurrent
// `atmos ai ask` (or any other consumer) invocations ran on the same
// machine — the slower writer's content would be silently overwritten
// while the slower reader could see partial JSON.
func WriteMCPConfigToTempFile(servers map[string]schema.MCPServerConfig, toolchainPATH string) (string, error) {
	config := GenerateMCPConfig(servers, toolchainPATH)

	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUtils.ErrMCPConfigMarshalFailed, err)
	}

	const tempFilePerms = 0o600

	// os.CreateTemp gives us a unique path per invocation. The `*` in the
	// pattern is replaced with a random suffix; the .json extension is
	// preserved so editors / file-browsers detect the file type correctly.
	tmpFile, err := os.CreateTemp("", "atmos-mcp-config-*.json")
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUtils.ErrMCPConfigWriteFailed, err)
	}
	tmpPath := tmpFile.Name()

	// CreateTemp opens with 0600 by default on Unix and the closest
	// equivalent on Windows, but be explicit so the contract is
	// preserved regardless of the OS umask.
	//
	// gosec G703 (path traversal) is a false positive on the os.Chmod /
	// os.Remove calls below: tmpPath comes directly from os.CreateTemp,
	// which returns a path it just constructed with a random suffix in
	// a directory it controls. There's no untrusted-input chain.
	if err := os.Chmod(tmpPath, tempFilePerms); err != nil { //nolint:gosec // tmpPath came from os.CreateTemp; no untrusted input.
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath) //nolint:gosec // tmpPath came from os.CreateTemp; no untrusted input.
		return "", fmt.Errorf("%w: %s: %w", errUtils.ErrMCPConfigWriteFailed, tmpPath, err)
	}

	if _, err := tmpFile.Write(append(data, '\n')); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath) //nolint:gosec // tmpPath came from os.CreateTemp; no untrusted input.
		return "", fmt.Errorf("%w: %s: %w", errUtils.ErrMCPConfigWriteFailed, tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath) //nolint:gosec // tmpPath came from os.CreateTemp; no untrusted input.
		return "", fmt.Errorf("%w: %s: %w", errUtils.ErrMCPConfigWriteFailed, tmpPath, err)
	}

	return tmpPath, nil
}

// copyEnv returns a copy of the env map with keys as written. Config loading
// keeps the spelling of mcp.servers.<name>.env keys, so names that differ only
// in case (TOKEN and token) are distinct variables and both are kept. The one
// exception is PATH on Windows, where the OS treats it case-insensitively: a
// configured "Path" is stored as "PATH" so injectToolchainPATH extends it instead
// of adding a second spelling. When both spellings are set, "PATH" wins.
func copyEnv(envMap map[string]string) map[string]string {
	result := make(map[string]string, len(envMap))
	for k, v := range envMap {
		key := envpkg.CanonicalEnvKey(k)
		if _, taken := result[key]; taken && k != key {
			continue
		}
		result[key] = v
	}
	return result
}

func copyStringMap(m map[string]string) map[string]string {
	result := make(map[string]string, len(m))
	for k, v := range m {
		result[k] = v
	}
	return result
}

const envPATH = "PATH"

// injectToolchainPATH prepends the toolchain PATH to the existing PATH in env.
// Deduplicates PATH entries to avoid bloated env variables.
func injectToolchainPATH(env map[string]string, toolchainPATH string) {
	var basePATH string
	if existing, ok := env[envPATH]; ok && existing != "" {
		basePATH = existing
	} else {
		basePATH = os.Getenv(envPATH) //nolint:forbidigo // Need system PATH as base for toolchain prepend.
	}

	// Combine toolchain PATH + base PATH and deduplicate.
	combined := toolchainPATH + string(os.PathListSeparator) + basePATH
	env[envPATH] = deduplicatePATH(combined)
}

// deduplicatePATH removes duplicate entries from a PATH string while preserving order.
func deduplicatePATH(pathStr string) string {
	seen := make(map[string]bool)
	var unique []string
	for _, dir := range filepath.SplitList(pathStr) {
		if dir == "" {
			continue
		}
		if !seen[dir] {
			seen[dir] = true
			unique = append(unique, dir)
		}
	}
	return strings.Join(unique, string(os.PathListSeparator))
}

// envReferencePattern matches a value that only references an environment variable, such as
// `${GITHUB_TOKEN}` or `$GITHUB_TOKEN`, optionally after an auth scheme such as `Bearer`.
// Such a value carries no secret itself, so it is not reported, unless it is a resolved value that
// only has this form (see environmentValues).
var envReferencePattern = regexp.MustCompile(`^\s*(?:[A-Za-z]+\s+)?(?:\$[A-Za-z_][A-Za-z0-9_]*|\$\{[A-Za-z_][A-Za-z0-9_]*\})\s*$`)

// sensitiveNameParts are substrings of env var and header names that usually hold credentials.
var sensitiveNameParts = []string{
	"TOKEN", "SECRET", "PASSWORD", "PASSWD", "API_KEY", "APIKEY", "API-KEY",
	"PRIVATE_KEY", "ACCESS_KEY", "CREDENTIAL", "AUTHORIZATION", "COOKIE",
}

// ClearTextSecrets lists the env and header values in config that look like secrets
// written in clear text, as "<server> env KEY" or "<server> header Name", sorted.
// A value looks like a secret when it matches a registered secret or a known secret
// pattern, or when its name suggests a credential (for example API_KEY or Authorization).
// Empty values and plain environment variable references are not reported.
func ClearTextSecrets(config *MCPJSONConfig) []string {
	defer perf.Track(nil, "mcp.client.ClearTextSecrets")()

	if config == nil {
		return nil
	}
	resolved := environmentValues()
	var found []string
	for name, server := range config.MCPServers {
		found = append(found, secretEntries(name, "env", server.Env, resolved)...)
		found = append(found, secretEntries(name, "header", server.Headers, resolved)...)
	}
	sort.Strings(found)
	return found
}

// environmentValues returns the values of the environment variables, trimmed as `!env` trims them.
// The configuration does not record which values `!env` resolved. A value with the form of a
// reference that is also the value of a variable, such as the password `$hunter`, was resolved:
// a reference names a variable and does not hold its value.
func environmentValues() map[string]bool {
	values := make(map[string]bool)
	for _, variable := range os.Environ() {
		_, value, _ := strings.Cut(variable, "=")
		values[strings.TrimSpace(value)] = true
	}
	return values
}

// secretEntries returns the entries of values that look like clear-text secrets.
func secretEntries(server, kind string, values map[string]string, resolved map[string]bool) []string {
	var found []string
	for key, value := range values {
		if looksLikeClearTextSecret(key, value, resolved) {
			found = append(found, fmt.Sprintf("%s %s %s", server, kind, key))
		}
	}
	return found
}

// looksLikeClearTextSecret reports whether value, stored under key, looks like a secret. Resolved
// holds the values of the environment variables.
func looksLikeClearTextSecret(key, value string, resolved map[string]bool) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || (envReferencePattern.MatchString(value) && !resolved[trimmed]) {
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

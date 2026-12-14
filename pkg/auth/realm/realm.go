// Package realm provides credential realm computation and validation for authentication isolation.
// A realm defines an isolated credential namespace, preventing collisions when the same identity
// names are used across different repositories or customer environments.
package realm

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	// EnvVarName is the environment variable name for overriding the auth realm.
	EnvVarName = "ATMOS_AUTH_REALM"

	// SourceEnv indicates the realm was set via environment variable.
	SourceEnv = "env"

	// SourceConfig indicates the realm was set via atmos.yaml configuration.
	SourceConfig = "config"

	// SourceAuto indicates GetRealm received no realm at all and returned an empty one. The config
	// package always resolves auth.realm before an auth manager is created (to the configured value, or to a
	// realm derived from the atmos.yaml path), so in normal use GetRealm does not return SourceAuto;
	// AuthConfig.RealmSource tells a derived realm from a configured one (see IsExplicit).
	SourceAuto = "auto"

	// MaxLength is the maximum allowed length for a realm value.
	MaxLength = 64

	// AutoValueLength is the length of the realm Atmos derives from the atmos.yaml path when no
	// realm is configured: the first 8 bytes of a SHA-256, as lowercase hex (pkg/config/auth_realm.go).
	AutoValueLength = 16
)

// autoValuePattern matches the exact format of the realm derived from the atmos.yaml path.
var autoValuePattern = regexp.MustCompile(fmt.Sprintf(`^[0-9a-f]{%d}$`, AutoValueLength))

// RealmInfo contains the computed realm value and its source.
type RealmInfo struct {
	// Value is the realm identifier used for credential isolation.
	Value string

	// Source indicates how the realm was determined: "env", "config", or "auto". A realm derived
	// from the atmos.yaml path is reported as "config"; see GetRealm.
	Source string
}

// GetRealm computes the authentication realm with the following precedence:
//  1. ATMOS_AUTH_REALM environment variable (highest priority)
//  2. configRealm, the auth.realm value of the loaded configuration
//  3. Empty realm (SourceAuto) when configRealm is empty
//
// configRealm is normally never empty: when neither ATMOS_AUTH_REALM nor auth.realm is set,
// pkg/config stores a realm derived from the atmos.yaml path in auth.realm (a 16-character hex
// hash of the normalized CliConfigPath (the directory holding atmos.yaml, or the joined
// value when several config sources are selected), or "default" without one; see
// pkg/config/auth_realm.go) and records that in AuthConfig.RealmSource. Such a realm is reported
// here with SourceConfig; use IsExplicit with AuthConfig.RealmSource to tell it from a configured
// one. The empty realm of step 3 only occurs for an auth config that did not go through pkg/config.
//
// Returns an error if a realm value (env var or config) contains invalid characters.
func GetRealm(configRealm, cliConfigPath string) (RealmInfo, error) {
	defer perf.Track(nil, "realm.GetRealm")()

	// Priority 1: Environment variable.
	if envRealm := os.Getenv(EnvVarName); envRealm != "" {
		if err := Validate(envRealm); err != nil {
			return RealmInfo{}, fmt.Errorf("%w: %s environment variable: %w", errUtils.ErrInvalidRealm, EnvVarName, err)
		}
		return RealmInfo{
			Value:  envRealm,
			Source: SourceEnv,
		}, nil
	}

	// Priority 2: Configuration file.
	if configRealm != "" {
		if err := Validate(configRealm); err != nil {
			return RealmInfo{}, fmt.Errorf("%w: auth.realm configuration: %w", errUtils.ErrInvalidRealm, err)
		}
		return RealmInfo{
			Value:  configRealm,
			Source: SourceConfig,
		}, nil
	}

	// Priority 3: No realm passed (the config did not go through pkg/config) - return empty.
	return RealmInfo{
		Value:  "",
		Source: SourceAuto,
	}, nil
}

// validRealmPattern matches valid realm characters: lowercase alphanumeric, hyphen, underscore.
var validRealmPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// invalidCharsPattern finds characters that are not allowed in realm values.
var invalidCharsPattern = regexp.MustCompile(`[^a-z0-9_-]`)

// Validate checks that a realm value contains only allowed characters and follows all rules.
//
// Validation rules:
//   - Must contain only lowercase letters (a-z), digits (0-9), hyphens (-), and underscores (_)
//   - Must not be empty
//   - Must not exceed MaxLength (64) characters
//   - Must not start or end with hyphen or underscore
//   - Must not contain consecutive hyphens or underscores
//   - Must not contain path traversal sequences (/, \, ..)
//
// Returns an error describing the validation failure, or nil if valid.
func Validate(input string) error {
	defer perf.Track(nil, "realm.Validate")()

	// Check for empty input.
	if input == "" {
		return fmt.Errorf("realm cannot be empty")
	}

	// Check maximum length.
	if len(input) > MaxLength {
		return fmt.Errorf("realm exceeds maximum length of %d characters: got %d", MaxLength, len(input))
	}

	// Check for path traversal sequences first (security).
	if strings.Contains(input, "/") || strings.Contains(input, "\\") || strings.Contains(input, "..") {
		return fmt.Errorf("realm cannot contain path traversal characters (/, \\, ..)")
	}

	// Check for invalid characters.
	if !validRealmPattern.MatchString(input) {
		invalidChars := invalidCharsPattern.FindAllString(input, -1)
		// Deduplicate invalid characters.
		seen := make(map[string]bool)
		var unique []string
		for _, ch := range invalidChars {
			if !seen[ch] {
				seen[ch] = true
				unique = append(unique, ch)
			}
		}
		return fmt.Errorf("realm contains invalid characters: %v (only lowercase letters, numbers, hyphens, and underscores are allowed)", unique)
	}

	// Check start character.
	if strings.HasPrefix(input, "-") || strings.HasPrefix(input, "_") {
		return fmt.Errorf("realm cannot start with hyphen or underscore")
	}

	// Check end character.
	if strings.HasSuffix(input, "-") || strings.HasSuffix(input, "_") {
		return fmt.Errorf("realm cannot end with hyphen or underscore")
	}

	// Check for consecutive hyphens or underscores.
	if strings.Contains(input, "--") || strings.Contains(input, "__") ||
		strings.Contains(input, "-_") || strings.Contains(input, "_-") {
		return fmt.Errorf("realm cannot contain consecutive hyphens or underscores")
	}

	return nil
}

// HasAutoValueFormat reports whether value has the exact format of the realm Atmos derives from
// the atmos.yaml path when no realm is configured: AutoValueLength lowercase hexadecimal
// characters. Such a realm never contains "_". Callers that only see the realm string use this to
// recognize the auto realm; a configured realm can have the same format, so callers that know the
// configured realm must exclude it themselves.
func HasAutoValueFormat(value string) bool {
	return autoValuePattern.MatchString(value)
}

// SourceDescription returns a human-readable description of where the realm came from.
func (r RealmInfo) SourceDescription(cliConfigPath string) string {
	switch r.Source {
	case SourceEnv:
		return fmt.Sprintf("%s environment variable", EnvVarName)
	case SourceConfig:
		return "atmos.yaml (auth.realm)"
	case SourceAuto:
		return "default (no realm isolation)"
	default:
		return r.Source
	}
}

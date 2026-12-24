package io

import (
	"encoding/json"
	"fmt"
	stdio "io"
	"os"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

var (
	// Data is the global writer for machine-readable output (stdout).
	// All writes are automatically masked based on registered secrets.
	// Use this for JSON, YAML, or any output meant for piping/automation.
	//
	// Example:
	//   fmt.Fprintf(io.Data, `{"version": "%s"}\n`, version)
	//
	// Safe default: Falls back to os.Stdout until Initialize() is called.
	Data stdio.Writer = os.Stdout

	// UI is the global writer for human-readable output (stderr).
	// All writes are automatically masked based on registered secrets.
	// Use this for messages, progress, logs meant for terminal display.
	//
	// Example:
	//   fmt.Fprintf(io.UI, "Processing...\n")
	//   logger := log.New(io.UI)
	//
	// Safe default: Falls back to os.Stderr until Initialize() is called.
	UI stdio.Writer = os.Stderr

	// GlobalContext holds the I/O context for advanced usage.
	globalContext Context
	initOnce      sync.Once
	initErr       error
	globalMu      sync.RWMutex
)

// Initialize sets up the global I/O writers with automatic masking.
// This should be called once in cmd/root.go PersistentPreRun.
// If not called explicitly, it will be called automatically on first use.
func Initialize() error {
	defer perf.Track(nil, "io.Initialize")()

	initOnce.Do(func() {
		globalMu.Lock()
		defer globalMu.Unlock()

		// Create I/O context
		globalContext, initErr = NewContext()
		if initErr != nil {
			// Fallback to unmasked writers on error
			Data = os.Stdout
			UI = os.Stderr
			return
		}

		// Register common secrets for auto-masking
		registerCommonSecrets(globalContext.Masker())

		// Set global writers (already wrapped with masking)
		Data = globalContext.Streams().Output()
		UI = globalContext.Streams().Error()
	})

	return initErr
}

// registerCommonSecrets automatically registers secrets from common environment variables.
// Note: We use os.Getenv here intentionally (not viper) because these are runtime
// secrets being detected, not configuration values.
func registerCommonSecrets(masker Masker) {
	// Register environment variable secrets
	registerEnvSecrets(masker)

	// Register common token patterns
	registerCommonPatterns(masker)
}

// registerEnvSecrets registers secrets from environment variables.
func registerEnvSecrets(masker Masker) {
	// AWS credentials
	registerEnvValue(masker, "AWS_ACCESS_KEY_ID", false)
	registerEnvValue(masker, "AWS_SECRET_ACCESS_KEY", true)
	registerEnvValue(masker, "AWS_SESSION_TOKEN", true)

	// GitHub tokens
	registerEnvValue(masker, "GITHUB_TOKEN", true)
	registerEnvValue(masker, "GH_TOKEN", true)

	// GitLab tokens
	registerEnvValue(masker, "GITLAB_TOKEN", true)
	registerEnvValue(masker, "CI_JOB_TOKEN", true)

	// Datadog
	registerEnvValue(masker, "DATADOG_API_KEY", true)
	registerEnvValue(masker, "DD_API_KEY", true)

	// Anthropic
	registerEnvValue(masker, "ANTHROPIC_API_KEY", true)
}

// registerEnvValue registers a value from an environment variable.
func registerEnvValue(masker Masker, envVar string, withEncodings bool) {
	value := os.Getenv(envVar) //nolint:forbidigo // Intentional use for runtime secret detection
	if value == "" {
		return
	}

	if withEncodings {
		masker.RegisterSecret(value)
	} else {
		masker.RegisterValue(value)
	}
}

// registerCommonPatterns registers regex patterns for common secret formats.
func registerCommonPatterns(masker Masker) {
	patterns := []string{
		`ghp_[A-Za-z0-9]{36}`,                        // GitHub PAT
		`gho_[A-Za-z0-9]{36}`,                        // GitHub OAuth
		`github_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59}`, // New GitHub PAT format
		`glpat-[A-Za-z0-9\-_]{20}`,                   // GitLab PAT
		`sk-[A-Za-z0-9]{48}`,                         // OpenAI API key
		`Bearer [A-Za-z0-9\-._~+/]+=*`,               // Bearer tokens
		`AKIA[0-9A-Z]{16}`,                           // AWS Access Key ID
		// Note: AWS Secret Access Keys are 40-char base64 strings, but too generic to pattern match.
		// They are captured via AWS_SECRET_ACCESS_KEY env var (registerEnvSecrets) and contextual
		// patterns when paired with access keys (masker.RegisterAWSAccessKey).
	}

	for _, pattern := range patterns {
		_ = masker.RegisterPattern(pattern)
	}
}

// registerCustomMaskPatterns registers user-defined patterns and literals from atmos.yaml.
// Invalid regex patterns log a warning but don't fail startup.
func registerCustomMaskPatterns(masker Masker, cfg *Config) {
	defer perf.Track(nil, "io.registerCustomMaskPatterns")()

	if cfg == nil {
		return
	}

	maskSettings := cfg.AtmosConfig.Settings.Terminal.Mask

	// Register custom literal values.
	for _, literal := range maskSettings.Literals {
		if literal != "" {
			masker.RegisterValue(literal)
		}
	}

	// Register custom regex patterns (warn on invalid, don't crash).
	for _, pattern := range maskSettings.Patterns {
		if pattern == "" {
			continue
		}
		if err := masker.RegisterPattern(pattern); err != nil {
			log.Warn("Skipping invalid mask pattern from atmos.yaml",
				"pattern", pattern, "error", err)
		}
	}
}

// MaskWriter wraps any io.Writer with automatic masking.
// Use this when you need to write to custom file handles with masking enabled.
//
// Example:
//
//	f, _ := os.Create("output.log")
//	maskedFile := io.MaskWriter(f)
//	fmt.Fprintf(maskedFile, "SECRET=%s\n", secret)  // Automatically masked
func MaskWriter(w stdio.Writer) stdio.Writer {
	defer perf.Track(nil, "io.MaskWriter")()

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		_ = Initialize()
		globalMu.RLock()
		ctx = globalContext
		globalMu.RUnlock()
	}
	if ctx == nil {
		return w // Return unmasked if initialization failed
	}
	return &maskedWriter{
		underlying: w,
		masker:     ctx.Masker(),
	}
}

// MaskString applies the global masker to a string and returns the masked value.
// It is useful for structured sinks that need to redact individual fields before
// serialization rather than wrapping a writer.
func MaskString(value string) string {
	defer perf.Track(nil, "io.MaskString")()

	if value == "" {
		return value
	}

	ctx := GetContext()
	if ctx == nil {
		return value
	}
	return ctx.Masker().Mask(value)
}

// RegisterSecret registers a secret value for masking.
// The secret and its common encodings (base64, URL, JSON) will be masked.
// This adds to the global masker used by io.Data and io.UI.
//
// Example:
//
//	apiToken := getToken()
//	io.RegisterSecret(apiToken)
//	fmt.Fprintf(io.UI, "Token: %s\n", apiToken)  // Automatically masked
func RegisterSecret(secret string) {
	defer perf.Track(nil, "io.RegisterSecret")()

	if secret == "" {
		return
	}

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		_ = Initialize()
		globalMu.RLock()
		ctx = globalContext
		globalMu.RUnlock()
	}
	if ctx == nil {
		return
	}

	// Delegate to masker's RegisterSecret which handles all encodings
	ctx.Masker().RegisterSecret(secret)
}

// RegisterValue registers a literal value for masking.
// Use this for values that don't need encoding variants.
//
// Example:
//
//	io.RegisterValue(sessionID)
func RegisterValue(value string) {
	defer perf.Track(nil, "io.RegisterValue")()

	if value == "" {
		return
	}

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		_ = Initialize()
		globalMu.RLock()
		ctx = globalContext
		globalMu.RUnlock()
	}
	if ctx == nil {
		return
	}

	ctx.Masker().RegisterValue(value)
}

// RegisterPattern registers a regex pattern for masking.
// Use this to mask values matching a specific pattern.
//
// Example:
//
//	io.RegisterPattern(`api_key=[A-Za-z0-9]+`)
func RegisterPattern(pattern string) error {
	defer perf.Track(nil, "io.RegisterPattern")()

	if pattern == "" {
		return nil
	}

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		if err := Initialize(); err != nil {
			return fmt.Errorf("failed to initialize global I/O context: %w", err)
		}
		globalMu.RLock()
		ctx = globalContext
		globalMu.RUnlock()
	}
	if ctx == nil {
		return errUtils.ErrIOContextNotInitialized
	}

	return ctx.Masker().RegisterPattern(pattern)
}

// ApplyMaskingConfig updates the global masker from an explicit config. This is used by
// subprocess runners that already have the fully resolved Atmos config even when viper's
// global settings were initialized earlier.
func ApplyMaskingConfig(cfg *Config) {
	defer perf.Track(nil, "io.ApplyMaskingConfig")()

	if cfg == nil {
		return
	}

	ctx := GetContext()
	if ctx == nil {
		return
	}

	masker := ctx.Masker()
	masker.SetEnabled(!cfg.DisableMasking)
	masker.SetReplacement(cfg.AtmosConfig.Settings.Terminal.Mask.Replacement)
	registerCustomMaskPatterns(masker, cfg)
}

// ReconcileMasking re-reads the masking configuration (CLI flags → env → atmos.yaml → default)
// and updates the global masker's enabled state to match. This is necessary because the global
// masker may be created early (before CLI flags are parsed), at which point the `--mask` flag
// value is not yet available — only its default. Call this from PersistentPreRun AFTER flags
// are parsed so `--mask=false` reliably disables masking (matching `ATMOS_MASK=false`).
func ReconcileMasking() {
	defer perf.Track(nil, "io.ReconcileMasking")()

	ctx := GetContext()
	if ctx == nil {
		return
	}
	cfg := buildConfig()
	ApplyMaskingConfig(cfg)
}

// MaskingEnabled reports whether the global masker is currently enabled. Inspection commands
// (describe/list) use this to decide whether to resolve `!secret` to the mask replacement
// without retrieving (and thus without requiring credentials).
func MaskingEnabled() bool {
	defer perf.Track(nil, "io.MaskingEnabled")()

	ctx := GetContext()
	if ctx == nil {
		return true // Fail safe: assume masking is on if I/O isn't initialized.
	}
	return ctx.Masker().Enabled()
}

// ContainsSecret reports whether value contains any registered secret literal as a
// substring, using the global masker. It is independent of the --mask display flag and
// is used to keep secret-bearing values off disk (e.g. out of Terraform varfiles).
// Returns false if the I/O context isn't initialized (no secrets could have been registered).
func ContainsSecret(value string) bool {
	defer perf.Track(nil, "io.ContainsSecret")()

	if value == "" {
		return false
	}

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		return false
	}

	return ctx.Masker().ContainsSecret(value)
}

// MatchesSecret reports whether value contains a registered secret literal or matches a
// registered secret pattern, using the global masker. Like ContainsSecret, it is independent
// of the --mask display flag, so it can warn about secrets written to disk while display
// masking is off. Returns false if the I/O context isn't initialized.
func MatchesSecret(value string) bool {
	defer perf.Track(nil, "io.MatchesSecret")()

	if value == "" {
		return false
	}

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		return false
	}

	return ctx.Masker().MatchesSecret(value)
}

// RegisterSecretValue registers every secret-bearing representation of a value with the
// masker, not only plain strings. Direct scalars are registered via their string form;
// maps and slices register only nested string leaves so common structured metadata such
// as booleans and ports do not mask unrelated output. Shared by the secrets resolver and
// sensitive-Terraform-output handling.
func RegisterSecretValue(v any) {
	defer perf.Track(nil, "io.RegisterSecretValue")()

	switch t := v.(type) {
	case nil:
		return
	case string:
		RegisterSecret(t)
		var structured any
		if json.Unmarshal([]byte(t), &structured) == nil {
			switch structured.(type) {
			case map[string]any, []any:
				registerStructuredSecretStrings(structured)
			}
		}
	case map[string]any, []any:
		registerStructuredSecretStrings(t)
	default:
		if s := fmt.Sprintf("%v", t); s != "" {
			RegisterSecret(s)
		}
	}
}

func registerStructuredSecretStrings(v any) {
	switch t := v.(type) {
	case string:
		RegisterSecret(t)
	case map[string]any:
		for _, child := range t {
			registerStructuredSecretStrings(child)
		}
	case []any:
		for _, child := range t {
			registerStructuredSecretStrings(child)
		}
	}
}

// GetContext returns the global I/O context for advanced usage.
// Most code should use io.Data and io.UI instead.
func GetContext() Context {
	defer perf.Track(nil, "io.GetContext")()

	globalMu.RLock()
	ctx := globalContext
	globalMu.RUnlock()

	if ctx == nil {
		_ = Initialize()
		globalMu.RLock()
		ctx = globalContext
		globalMu.RUnlock()
	}
	return ctx
}

// Reset clears the global I/O context and resets the initialization state.
// This is primarily used in tests to ensure clean state between test executions.
// The next call to Initialize() will pick up the current os.Stdout/os.Stderr values.
//
// Concurrency: While this function is internally thread-safe (uses globalMu), the caller
// MUST ensure no concurrent I/O operations are in progress when calling Reset().
// Calling Reset() during active writes can cause undefined behavior or lost output.
func Reset() {
	defer perf.Track(nil, "io.Reset")()

	globalMu.Lock()
	defer globalMu.Unlock()

	globalContext = nil
	initOnce = sync.Once{}
	initErr = nil
	// DO NOT set Data/UI to os.Stdout/os.Stderr here - that would capture
	// whatever stdout/stderr happen to be at Reset() time (e.g., a test pipe).
	// Instead, leave them unmodified so Initialize() will set them correctly
	// based on the CURRENT os.Stdout/os.Stderr when Initialize() runs.
	// Initialize() is called automatically by PersistentPreRun in each test.
}

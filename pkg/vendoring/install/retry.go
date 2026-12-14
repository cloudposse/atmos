package install

import (
	"github.com/cloudposse/atmos/pkg/schema"
)

// effectiveRetryConfig returns the retry policy for one vendored source: the global `vendor.retry`
// from atmos.yaml as the default, with every field the source's own `retry` block sets taking
// precedence. Returns nil when neither is configured, which leaves the downloader's own default in
// place. The returned value never aliases the global configuration, so callers cannot mutate it.
func effectiveRetryConfig(atmosConfig *schema.AtmosConfiguration, source *schema.RetryConfig) *schema.RetryConfig {
	var global *schema.RetryConfig
	if atmosConfig != nil {
		global = atmosConfig.Vendor.Retry
	}
	switch {
	case global == nil:
		return source
	case source == nil:
		merged := *global
		return &merged
	}

	merged := *global
	if source.MaxAttempts != nil {
		merged.MaxAttempts = source.MaxAttempts
	}
	if source.BackoffStrategy != "" {
		merged.BackoffStrategy = source.BackoffStrategy
	}
	if source.InitialDelay != nil {
		merged.InitialDelay = source.InitialDelay
	}
	if source.MaxDelay != nil {
		merged.MaxDelay = source.MaxDelay
	}
	if source.RandomJitter != nil {
		merged.RandomJitter = source.RandomJitter
	}
	if source.Multiplier != nil {
		merged.Multiplier = source.Multiplier
	}
	if source.MaxElapsedTime != nil {
		merged.MaxElapsedTime = source.MaxElapsedTime
	}
	if source.Conditions != nil {
		merged.Conditions = source.Conditions
	}
	return &merged
}

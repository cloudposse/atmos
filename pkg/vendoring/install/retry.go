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
	overlayRetryConfig(&merged, source)
	return &merged
}

// overlayRetryConfig copies every field that src sets onto dst.
func overlayRetryConfig(dst, src *schema.RetryConfig) {
	overlayPtr(&dst.MaxAttempts, src.MaxAttempts)
	overlayPtr(&dst.InitialDelay, src.InitialDelay)
	overlayPtr(&dst.MaxDelay, src.MaxDelay)
	overlayPtr(&dst.RandomJitter, src.RandomJitter)
	overlayPtr(&dst.Multiplier, src.Multiplier)
	overlayPtr(&dst.MaxElapsedTime, src.MaxElapsedTime)
	if src.BackoffStrategy != "" {
		dst.BackoffStrategy = src.BackoffStrategy
	}
	if src.Conditions != nil {
		dst.Conditions = src.Conditions
	}
}

// overlayPtr sets *dst to src when src is non-nil.
func overlayPtr[T any](dst **T, src *T) {
	if src != nil {
		*dst = src
	}
}

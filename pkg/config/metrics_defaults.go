package config

import (
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// DisableMetricsSummaryByDefault makes the default explicit for scripts and Git hooks
// while preserving user settings.
func DisableMetricsSummaryByDefault(config *schema.AtmosConfiguration) {
	defer perf.Track(nil, "config.DisableMetricsSummaryByDefault")()

	if config != nil && config.Settings.Metrics.Enabled == nil {
		disabled := false
		config.Settings.Metrics.Enabled = &disabled
	}
}

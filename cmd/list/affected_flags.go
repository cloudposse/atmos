package list

import (
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
)

// WithAffectedFormatFlag adds the output format flag for list affected, which renders
// table, json, yaml, csv, and tsv (no tree or matrix view).
// Used by: affected.
func WithAffectedFormatFlag(options *[]flags.Option) {
	defer perf.Track(nil, "list.WithAffectedFormatFlag")()

	*options = append(
		*options,
		flags.WithStringFlag(flagFormat, "f", "", "Output format: table, json, yaml, csv, tsv"),
		flags.WithEnvVars(flagFormat, "ATMOS_LIST_FORMAT"),
		flags.WithValidValues(flagFormat, "table", "json", "yaml", "csv", "tsv"),
	)
}

package exec

import (
	errUtils "github.com/cloudposse/atmos/errors"
)

// describeFormatJSON is the `describe component --format` value for JSON output.
const describeFormatJSON = "json"

// checkDescribeComponentProvenanceFormat rejects an explicit --provenance combined with
// --format json. Provenance is rendered as annotated YAML (inline comments), which JSON
// cannot carry, so honoring both flags would print YAML where JSON was requested. The
// `describe.provenance` config default never applies to JSON output, so only an explicit
// --provenance can reach this combination.
func checkDescribeComponentProvenanceFormat(params *DescribeComponentParams) error {
	if !params.ProvenanceExplicit || !params.Provenance || params.Format != describeFormatJSON {
		return nil
	}
	return errUtils.Build(errUtils.ErrProvenanceFormatUnsupported).
		WithExplanation("Provenance is rendered as YAML with inline comments, which JSON output cannot carry.").
		WithHint("Use `--format yaml` (the default) to see provenance annotations.").
		WithHint("Use `--provenance=false` to get plain JSON output.").
		WithExitCode(2).
		Err()
}

package exec

import (
	"errors"

	errUtils "github.com/cloudposse/atmos/errors"
)

// explainRepositoryWideYAMLFunctionFailure enriches a `!terraform.state` failure the backend
// classified as an access failure (ErrTerraformStateInaccessible) with the flags that resolve
// it, but only when the describe is scanning the whole repository (no `--stack` filter).
//
// An unfiltered `atmos describe stacks` evaluates every component in every stack. In a
// multi-account repository each stage keeps its Terraform state in its own account, so one set
// of credentials can rarely read all of them, and a raw S3 `AccessDenied` says nothing about
// how to proceed. See https://github.com/cloudposse/atmos/issues/2566.
//
// The error reaches this point only when it was not degraded: under `--error-mode=strict`, or
// in warn/silent mode for a project pinned to an edition before degradation was introduced.
// The hints name the remedy that applies to each case. Everything else — a scoped run, or a
// failure that is not an access failure (a corrupt state file, a misspelled backend, a manifest
// defect) — gets the error back untouched, because none of these remedies would fix it.
//
// Enrichment is transparent to `errors.Is`: callers branch on sentinels propagated from the
// inner describe, and those must keep matching through the added hints.
func (p *describeStacksProcessor) explainRepositoryWideYAMLFunctionFailure(err error, componentName, stackName string) error {
	if err == nil || p.filterByStack != "" || !errors.Is(err, errUtils.ErrTerraformStateInaccessible) {
		return err
	}

	builder := errUtils.Build(err).
		WithHintf("Atmos evaluated the YAML functions of every component in every stack; a `!terraform.state` read for component `%s` in stack `%s` was refused by its backend with the current credentials.", componentName, stackName)
	switch {
	case !degradesInaccessibleState(p.atmosConfig):
		builder = builder.WithHint("This project's `edition` pin predates degrading unreadable Terraform state. Move the pin to `2026-12-02` or later so the default `warn` error mode shows these values as `(computed)` and keeps going.")
	case p.onWarning == nil:
		// Strict mode can come from `--error-mode=strict` or from `describe.error_mode` in
		// atmos.yaml, so name the flag that overrides either source.
		builder = builder.WithHint("Run with `atmos describe stacks --error-mode=warn` to show values Atmos cannot read as `(computed)` and keep going, with a summary of what was degraded.")
	}
	return builder.
		WithHintf("Or narrow the run to fewer components: `atmos describe stacks --stack %s`. This only limits which components are evaluated; a `!terraform.state` inside that stack can still read another account's state.", stackName).
		WithHint("Or skip the credential-backed function: `atmos describe stacks --skip terraform.state`.").
		WithHint("Or disable YAML function processing entirely: `atmos describe stacks --process-functions=false`.").
		WithContext("component", componentName).
		WithContext("stack", stackName).
		Err()
}

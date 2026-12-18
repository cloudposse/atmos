# Fix: Assorted command, configuration, and documentation fixes

**Date:** 2026-12-14

## Summary

A set of independent fixes across stack processing, devcontainers, AWS security and compliance
commands, version constraints, editions, policy explanations, stores, toolchain help, and help-topic
routing. Each fix makes the code match its documented behavior or corrects documentation that
described behavior the code never had.

## Context

Each item below was verified against the code on this branch before it was changed. Where the
documented behavior was intended and missing, the code was fixed with tests. Where the code is
deliberate and the documentation overstated it, the documentation was corrected instead.

## Changes

- **Component-type defaults for custom component types.** The stack-level `container:` and
  `emulator:` sections (and the section named after any custom component type) were ignored, although
  the docs describe them as defaults for every component of that type, like `terraform:`. Stack
  processing now deep-merges that section beneath each custom component (after `metadata.inherits`
  resolution, so the component's own and inherited values win). `metadata` in the type section is
  ignored, matching built-in types, and reserved stack sections (`vars`, `settings`, `import`, ...)
  are never treated as type defaults. A non-map type section is a configuration error.
  (`internal/exec/stack_processor_custom_type_defaults.go`)
- **`ATMOS_CONTAINER_RUNTIME` overrides a devcontainer's `settings.runtime`.** The configured runtime
  used to win over the environment variable, contrary to the documented environment-over-config
  precedence. The environment variable now wins; an invalid value from the environment gets a hint
  that names the variable. `pkg/container.RuntimeFromEnv` centralizes reading it.
- **`atmos aws security analyze` honors `aws.security.default_severity`.** The `--severity` flag
  defaulted to `critical,high`, so the configured default was never used. The flag default is now
  empty: an explicit `--severity` wins, then `default_severity`, then `critical,high`.
- **`aws.security.sources` documented as unused.** No command reads the per-service toggles; the
  `--source` flag selects finding sources. The configuration docs no longer present the section, and
  the schema field comment and generated JSON schema describe it as unused (still accepted).
- **`aws.security.max_findings: 0` documentation.** A config value of `0` cannot be told apart from
  unset and falls back to the default of 500. The docs and schema now say so and point to
  `--max-findings 0` / `ATMOS_AWS_SECURITY_MAX_FINDINGS=0` for unlimited results.
- **`atmos aws compliance report` documentation and help.** The report does not map failing
  controls to Atmos components, and `--stack` only labels the report (it does not filter Security Hub
  results). The command docs and long help now say so, the default framework selection is described
  accurately, and the stack-comparison example was replaced.
- **`atmos aws compliance report --format` help lists `sarif` and `ocsf`**, which the command
  already accepts.
- **Missing compliance data warns for every format.** The "No compliance data available for
  framework" warning was printed only for Markdown output, so JSON/SARIF/OCSF users silently got a
  partial report. The warning now goes to stderr for every format. The render loop moved into
  `renderComplianceReports`, tested with a generated `FindingFetcher` mock.
- **Invalid version constraint syntax is fatal under `silent` enforcement.** The `silent` early
  return ran before the syntax check, so an invalid `version.constraint.require` was accepted. The
  syntax is now checked first, as the docs state.
- **`atmos doctor --help=all` and `atmos policy ... --help=all` work.** The help footer advertises
  `--help=<topic>`, but doctor and policy inspection are dispatched before help-topic normalization,
  so Cobra parsed `all` as a boolean and failed. Both dispatch paths now normalize help topics first.
- **`atmos describe edition` reports `env` for `ATMOS_EDITION`.** The global `edition` key is bound to
  `ATMOS_EDITION`, so the flag check saw the environment value and reported `flag`. A global value
  that only mirrors the environment variable is no longer treated as the flag unless `--edition` is
  on the command line.
- **`settings.experimental: disable`/`error` documentation.** These modes also reject experimental
  settings (`edition`, `settings.yaml.key_delimiter`), which makes every command that loads project
  configuration fail while such a setting is present (offline `atmos policy` inspection is unaffected). The docs now say so.
- **Stores documentation for `secret: true` on Redis/Artifactory.** The store is skipped with a
  warning (no plaintext write), not a startup failure; the docs now describe that behavior.
- **AWS Secrets Manager store assumes `read_role_arn` / `write_role_arn`.** The options were
  documented but ignored, so operations used the base credentials. Reads, listing, and existence
  checks now assume `read_role_arn`; writes and deletes assume `write_role_arn`, mirroring the SSM
  store. STS calls use the store's configuration, including its `endpoint`, as the SSM store does, and
  expired-credential failures keep the authentication-unavailable marker. A refused role is reported as
  a permission denial, so a `!store.get ... | default` value cannot hide it.
  (`pkg/store/providers/aws_secrets_manager_roles.go`)
- **`!store.get` documentation for `default` with `query`.** A default is returned verbatim and the
  query is applied only to a found value; the syntax summary and example no longer imply otherwise.
- **`--explain` gate lines omit the empty rule name.** Gate events printed
  `policy: command : gate reached`; they now print `policy: command: gate reached`.
- **`atmos list values` / `list vars` keep a policy denial's exit code.** Stack-processing errors were
  wrapped with `%v`, dropping the cause from the error chain, so a denied YAML function exited `1`
  instead of `77`. The wrap now uses `%w`.
- **`--toolchain-path` help.** The flag showed `(default .tools)`, but the effective default is
  `toolchain.install_path`, else the XDG cache toolchain directory, else `.tools`. The flag default is
  now empty (the value is only applied when set) and the help describes the real default.
- **Stale install-path comments in `pkg/toolchain/pr_artifact.go`** now describe the real location
  under `GetInstallPath()`.

## Validation

- `go build ./...`
- `go test` for `./internal/exec/`, `./pkg/devcontainer/`, `./pkg/container/`, `./cmd/aws/...`,
  `./pkg/aws/security/`, `./pkg/config/...`, `./pkg/store/...`, `./cmd/list/`, `./cmd/toolchain/`,
  `./pkg/toolchain/`, `./pkg/schema/`, `./cmd/`, `./cmd/doctor/`, `./pkg/datafetcher/`,
  `./cmd/devcontainer/`.
- New tests were confirmed to fail before the corresponding fix where a reproduction was possible
  (custom component-type defaults, help topics for doctor/policy, edition source).
- Manual reproduction with a locally built binary on scratch fixtures: `atmos list values` with a
  denying function rule (exit `1` before, `describe stacks` already `77`), `atmos doctor --help=all`
  and `atmos policy check --help=all` (exit `2`/`1` before).
- `go test ./tests -run 'TestCLICommands/atmos_toolchain_--help$' -regenerate-snapshots` (snapshot
  diff reviewed).
- `gofumpt -l` and `go vet` on the changed packages.
- Help casts regenerated with `atmos --chdir=demo/casts casts generate screengrabs cli --filter`
  (`atmos-aws-security-analyze--help.cast`, `atmos-aws-compliance-report--help.cast`,
  `atmos-toolchain--help.cast`).
- `cd website && npm run build`.
- golangci-lint was not run locally; CI runs it.

## Follow-ups

None.

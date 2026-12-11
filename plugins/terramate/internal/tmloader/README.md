# Terramate inventory loader

Cloud Posse extracted this loader on **December 7, 2026** from Terramate **v0.17.4**, commit `05d3c6e82b2d6b5e0e4ddcbec45fe3170c43ea97`. Terramate GmbH and the upstream contributors wrote the parser, evaluator, and stack validation code. Cloud Posse maintains this copy for Atmos. [Upstream source at the fork point](https://github.com/terramate-io/terramate/tree/05d3c6e82b2d6b5e0e4ddcbec45fe3170c43ea97)

## Why we forked

Upstream’s configuration loader and filesystem scanner import Terragrunt v0.82.0 even when the caller disables Terragrunt module discovery. Dependency review flagged that version for **CVE-2026-45099** (file deletion via module manifests) and **CVE-2026-64672** (temporary-file handling in the catalog command). These are findings against the dependency. Atmos uses this loader for Terramate inventory. A direct upgrade breaks the upstream imports because patched Terragrunt releases no longer expose the same Go packages. [CVE-2026-45099 advisory](https://github.com/advisories/GHSA-8394-6f8r-whxg) · [CVE-2026-64672 advisory](https://github.com/advisories/GHSA-wv6g-x823-wx9m)

## What we carry

- `loader.go` adapts directory traversal from upstream `config/config.go` and inventory collection from `config/stack.go`. It passes root experiments to the parser, honors skip markers, validates the project before Atmos filters it, and checks stack IDs across directories.
- `stack.go` carries stack metadata, validation, and project-relative watch paths from upstream `config/stack.go`. The local path check also rejects escapes into a sibling directory whose name shares the root’s prefix.
- `upstream/` contains the Go parser, expression evaluator, standard functions, and their supporting packages with local import paths. Local parser fixes cover nested import ancestry, project path boundaries, inherited experiments, null list elements, and grouped object expressions. The filesystem scanner handles Terramate files without importing Terragrunt. The cloud package contains only the region definitions used to validate configuration.

The fork also carries upstream regression tests for HCL expression evaluation and formatting, error diagnostics, and tag validation. The plugin coverage job instruments the entire module so inventory tests exercise these packages in the same report.

When updating, compare against the pinned source above, preserve file headers, and review parser, traversal, and stack validation changes together. Run `go test ./...` from `plugins/terramate` and check both `go list -m all` and `go list -deps .` for the Terragrunt module. If upstream releases an independently usable inventory loader, reassess the local copy.

## License and source

The extracted code and modifications are distributed under the [Mozilla Public License 2.0](LICENSE). The [upstream third-party notice](ThirdPartyNotice.txt) is retained for provenance. The source corresponding to an Atmos build is in `plugins/terramate/internal/tmloader` at that build’s Atmos Git revision.

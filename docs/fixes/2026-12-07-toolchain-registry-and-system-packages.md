# Fix: Toolchain registry selection and system package inspection

**Date:** 2026-12-07

## Summary

A mise search result now identifies the catalog that supplied it. Package inspection also handles cold distro caches and reports installed versions when a newer candidate is available.

## Context

Searching a secondary mise catalog for a tool and copying its name into an install command could select the higher-priority catalog's binary. On stock Alpine, apk returned a valid installed BusyBox revision and a missing-index warning in the same query. Atmos treated the warning as a failure. On a fresh Debian image, the plan for a missing package suggested repeating the install command even though apt had no indexes.

The Packer, Helmfile and Floci CI jobs also failed while installing tools from an Aqua source configured as a GitHub tree URL. GitHub returned an HTML page with status 200, which Atmos attempted to parse as YAML.

A project pinned `system:yq 4.54.3` and defined `query` as an alias. Direct lookup rejected Homebrew's installed 4.53.3, while running the alias silently executed that version. Adding through the alias could also create conflicting declarations.

## Changes

- System package lookup and manifest writes share a recipe identity. Both spellings honor the same pin, and an explicit replacement updates the existing declaration under the manifest lock.
- The `system` version delegates executable selection to the inherited PATH. A shell, custom command or nested tool can use it without installing a package. Frozen execution treats it as an external executable.

- Named mise results expose a catalog-qualified identifier such as `mise:secondary/demo`. Both search commands rank exact matches before applying the limit and emit an empty JSON array for a successful query with no results.
- Alpine accepts installed package evidence alongside warnings from a successful, parseable apk query. Apt checks for usable indexes when a package lookup returns no candidate. Its diagnostic recommends `apt-get update` when indexes are missing.
- Version enumeration includes the concrete installed version alongside the manager's candidate. A `present` declaration continues to describe the requirement.
- Aqua handles GitHub tree and blob source URLs and uses the full upstream recipe loader for the official catalog, including its checksum, verification and package-index handling.
- Toolchain command help includes a copyable system-package example. The aggregate search acceptance snapshot uses two local catalogs with fixed contents. The packages command links to its dedicated CLI documentation, and command-environment tests supply their own offline Terraform catalog.
- Range resolution checks each concrete version against the dependency and its mise backend. Locking uses the selected recipe’s version source and carries the concrete repository through artifact lookup.
- Explicit dependency overrides and aliases use catalog identity. Distinct repositories sharing a binary name reach conflict detection, and merged version constraints preserve each alternative.
- Configured Aqua indexes retain source-specific offline identity evidence. Search filters handle ordinary absence, native installs honor cancellation, and Nix can recognize a matching installed profile when its current package source is unavailable.

- Native install previews resolve shorthand through the selected catalog. When two packages match, the preview reports their names before attempting an install.
- The shared manifest parser recognizes inline comments after whitespace. Editing a pin preserves standalone notes, comments on other declarations, and the file’s existing line endings.
- A version-qualified info request produces a directly usable install command. Plain terminal errors display aliases and versions literally, including when the installed host version differs from the project pin.

- Qualified mise requests preserve the catalog, backend version bounds and full Aqua subpackage name through discovery, inspection, proxy execution and updates. An unqualified request can select a usable lower-priority registry.
- Explicit dependencies take precedence over commands bundled with another tool. The installer retains the provider associated with a local artifact across cache cleanup and retries incomplete lockfile writes.
- Native installs in a mixed batch record each successful explicit request. A cold Nix query can retry online during the install planning stage.
- Nested tool execution records the managed directories added to PATH. External lookup recognizes symlink-equivalent proxy directories. GitHub Actions output writes directories in the order its runner needs to preserve precedence.

## Validation

A network-disabled Alpine container resolved BusyBox 1.37.0-r20 to `/bin/busybox`. A cold Debian container produced the index-remediation message, and a warm Debian fixture distinguished a genuine package miss. Read-only Homebrew inspection returned installed yq 4.53.3 ahead of candidate 4.54.3 with a limit of one.

An isolated project with two mise catalogs providing the same shorthand installed and executed the checksum-verified binary from the lower-priority catalog using its search locator. Both search commands returned an exact match with a limit of one and an empty JSON array for a missing tool.

A clean copy of the Packer example installed Packer 1.14.2 and inspected the Alpine template. The Helmfile example's registry configuration installed Helm 3.21.2, Helmfile 1.6.0 and kubectl 1.31.3. The Floci fixture installed and executed OpenTofu 1.12.6. The registry tests and the startup, scoped-version and command documentation checks passed under the race detector.

A loopback field test configured two Aqua indexes that both defined the same repository. Only the lower-priority index supplied the requested executable. After installation, the test shut down both indexes, ran `toolchain env`, resolved the installed binary with `toolchain which` under the never-install policy, and executed it.

The Terraform mixin plan acceptance test now leaves its output with the test runner. Its previous pipe capture read only after Terraform exited, allowing a full Windows pipe to block the command. The installation assertion passed locally with trace logging enabled. The original Windows shard timed out without naming a test.

Real Homebrew checks exercised the 4.53.3/4.54.3 mismatch in both alias directions. Isolated projects exercised missing and replaced external executables, a mixed native/host/PATH install, and frozen execution with unchanged lockfile bytes. Custom commands used the inherited executable across all four install policies.

Two isolated CLI runs retained comments while adding a PATH-provided tool, reported both matching Aqua packages for an ambiguous dry run, and returned the selected version for an explicitly qualified info request. A Homebrew version mismatch produced the same literal alias and pin in both `which` and `exec`.

A flat Node package bundling npm and an npm package bundling Node ran the requested Node 26.8.2 and npm 11.6.2 in a child process. With both test registries shut down after cache cleanup, the CLI resolved installed tools and a ranged dependency from local state. A mixed batch retained the successful native pin when another download returned HTTP 404.

On Windows AMD64, child processes selected the external executable when a managed directory contained a competing command. The Windows command-exposure tests and nested process tests each passed twice. On macOS ARM64, an isolated installation of `mise:kubectl@1.31.3` executed and reported v1.31.3.

## Follow-ups

The [toolchain PRD](../prd/toolchain-system-packages-and-mise-registry.md#frozen-installs-and-mise-parity) proposes separate frozen artifact installation and explicit host-package application.

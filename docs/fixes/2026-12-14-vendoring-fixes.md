# Fix: Vendoring commands agree with `vendor pull` on manifests, refs, selectors, dry runs, and retries

**Date:** 2026-12-14

## Summary

Several vendoring commands disagreed with `atmos vendor pull` or with their own documentation.
`atmos list vendor` now finds, merges, and renders the vendor manifest the way `vendor pull` does, except that it shows a declared version range as written instead of resolving it.
`vendor update`, `vendor diff`, `vendor verify --tags`, and `vendor clean --tags` resolve
extensionless `spec.imports`. `vendor verify` and `vendor clean` fail when a selector matches no
locked component. `vendor pull --dry-run` fails on lock drift under strict enforcement. The global
`vendor.retry` now applies to every Git source. JIT source provisioning appends `version` as
`?ref=` only for Git sources.

## Context

- `atmos list vendor` required `vendor.base_path` in `atmos.yaml` (while `vendor pull` falls back to
  `vendor.yaml`), ignored `spec.imports`, and replaced only literal `{{ .Component }}` /
  `{{ .Version }}` placeholders in target paths, leaving Sprig expressions unrendered. It also
  rejected component manifests declaring the documented `kind: ComponentVendorConfig`, and it carried
  test-only branches: a hard-coded result returned whenever the base path contained a particular
  string, and a filter shortcut that matched any component containing `vpc` or `ecs`.
- Imports were resolved with an extension lookup only by `vendor pull`. The manifest walker used by
  `vendor update`, `vendor diff`, and the `--tags` selectors read the import path verbatim, so an
  import written without `.yaml` (which the imports documentation allows) failed with a read error.
- `vendor verify --component <name>` and `vendor clean --component <name>` exited 0 when `<name>` had
  no entry in `vendor.lock.yaml`, although both pages document that a selector matching nothing is
  an error.
- `vendor pull --dry-run` skipped the lock check entirely, so `--lock-enforcement strict` passed a dry
  run that the real run would refuse.
- `vendor.retry` in `atmos.yaml` was parsed but never read; only a source's own `retry` block reached
  the downloader, contrary to the configuration reference.
- The source provisioner (`terraform/helmfile/packer source`, CloudFormation sources) appended
  `?ref=<version>` to every URI, changing the requested object for S3, GCS, HTTP archive, OCI, and
  local sources. The documentation says the ref is appended only for Git sources.

## Changes

- `pkg/list/list_vendor_manifest.go` (new), `pkg/list/list_vendor.go`: `GetVendorInfos` locates the
  manifest with `exec.ReadAndProcessVendorConfigFile` (same lookup as `vendor pull`, no
  `vendor.base_path` requirement), follows imports with `exec.ProcessVendorImports` (the existing
  import walker, now exported), and renders target paths with `exec.ProcessTmpl` (same template
  functions as `vendor pull`). Manifest paths are shown relative to the Atmos base path. Removed the
  test-only hard-coded result and filter shortcut, the old directory scanner, and the placeholder
  replacer; component manifests with `kind: ComponentVendorConfig` are accepted.
- `pkg/vendoring/files.go`: imports without an extension resolve to the first existing `.yaml`,
  `.yml`, `.yaml.tmpl`, or `.yml.tmpl` file, matching `vendor pull`.
- `pkg/vendoring/lockfile/selection.go` (new), `pkg/vendoring/lockfile/lockfile.go`,
  `cmd/vendor/verify.go`, `errors/errors_runtime.go`: `RequireSelectedArtifacts` returns
  `ErrVendorSelectorNoLockMatch` (with an explanation and hint) when a non-empty selection matches no
  lock entry; `vendor clean` (before touching anything) and `vendor verify` use it.
- `pkg/vendoring/install/install.go`, `pkg/vendoring/install/batch.go`: under strict enforcement a dry
  run runs the read-only materialization check and fails with `ErrLockDriftBlocked` on drift; it
  still returns every package for the preview. Warn and silent dry runs are unchanged.
- `pkg/vendoring/install/retry.go` (new), `pkg/vendoring/install/fetch.go`: the global `vendor.retry`
  is the default retry policy for every Git fetch; fields set in a source's own `retry` block
  override the matching global fields.
- `pkg/provisioner/source/version_ref.go` (new), `pkg/provisioner/source/vendor.go`: `version` is
  appended as `?ref=` only for Git sources (`git::`, `git://`, `ssh://`, SCP-style, Git hosts over
  HTTPS, scheme-less hosts that are not object stores or archives). S3, GCS, HTTP downloads, OCI,
  `file://`, and local paths are left unchanged.
- Docs: `list-vendor.mdx` (manifest lookup, imports, rendering), `vendor-pull.mdx` (`--dry-run`),
  `cli/configuration/vendor.mdx` (`retry` layering, strict applies to dry runs), and
  `vendor/config/sources.mdx` (per-source `retry` falls back to `vendor.retry`).

## Validation

- `go build ./...`.
- `go vet` on `pkg/provisioner/source`, `pkg/vendoring/...`, `cmd/vendor`, `cmd/list`, `pkg/list`,
  `internal/exec`, `errors`.
- `go test` with coverage on `pkg/provisioner/source`, `pkg/vendoring/...`, `cmd/vendor`, `cmd/list`,
  `pkg/list`, `errors`, plus `go test ./internal/exec -run 'Vendor|ProcessVendorImports'`.
- New tests, each written to fail before its fix: `TestGetVendorInfos_DefaultManifestWithoutVendorBasePath`,
  `TestGetVendorInfos_FollowsManifestImports`, `TestGetVendorInfos_VendorBasePathDirectory`,
  `TestGetVendorInfos_ErrorsAndEmptyProjects`, `TestRenderVendorTarget`,
  `TestCollectManifestFiles_ResolvesExtensionlessImports`,
  `TestVendorVerifyCmd_SelectorMatchingNoLockEntryErrors`,
  `TestVendorCleanCmd_SelectorMatchingNoLockEntryErrors`, `TestRequireSelectedArtifacts`,
  `TestFilterPending_DryRunAppliesStrictEnforcement`, `TestInstallBatchDryRunStrictBlocksOnDrift`,
  `TestEffectiveRetryConfig`, `TestUsesGitRef`, `TestResolveSourceURIAppendsRefOnlyForGitSources`.
- `gofumpt -l` on changed Go files (clean).
- golangci-lint was not run (not available in this environment).

## Follow-ups

None.

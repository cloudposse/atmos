# Fix: limit the Terraform registry cache certificate to the local proxy

**Date:** 2026-12-23

## Summary

The Terraform registry cache proxy certificate can now only sign certificates for the local
proxy: `localhost`, `127.0.0.1` and `::1`. A certificate created by an earlier Atmos version is
replaced on the next run, and Atmos asks the user to run `atmos terraform cache trust` again,
which also removes the replaced certificate from the OS trust store. Certificate regeneration
is serialized across concurrent Atmos processes. The CI cache no longer stores the certificate
directory, at the default or a configured registry cache location.

## Context

The Terraform registry cache serves its loopback HTTPS proxy with a self-signed certificate
that is its own CA. On macOS and Windows, `atmos terraform cache trust` adds it to the OS trust
store as a root. The certificate had no name constraints and no path length limit, so its key
could sign certificates for any host, and the OS would accept them.

The CI cache archives the whole Atmos XDG cache root, which included `terraform/registry/tls`
with the private key. The registry cache root can be moved with
`components.terraform.cache.location`, so the directory is not always at that path.

Concurrent Atmos processes that found a missing or expired certificate each generated a new
one and wrote the certificate and key in place, so their writes could interleave and leave a
certificate paired with another process's key. On Windows, `untrust` removes the entry by the
hash of the current certificate, so after a replacement the old entry could not be removed by
Atmos.

## Changes

- `pkg/terraform/cache/tls.go`: the certificate gets critical name constraints (permitted DNS
  domain `localhost`, permitted IP ranges `127.0.0.1/32` and `::1/128`) and a path length of `0`.
  `loadProxyCert` no longer reuses a certificate without exactly these constraints, so the
  certificate is regenerated. `ensureProxyCert` sets `Replaced` when a certificate file was
  already on disk (no constraints, near expiry, unreadable, or key mismatch).
- `pkg/terraform/cache/cache.go`: when a certificate was replaced and the platform uses the OS
  trust store (macOS, Windows), `Start` shows a `ui.Warning` that the certificate was renewed
  and `atmos terraform cache trust` must be run again. First-time generation keeps the existing
  success message. On Linux/BSD no warning is shown, because Atmos rebuilds the
  `SSL_CERT_FILE` bundle on every run.
- `pkg/terraform/cache/cachepaths` (new): holds `terraform/registry` and `tls`
  so `pkg/ci/cache` can refer to them without importing the registry cache package.
  `backend.go` and `tls.go` use these constants.
- `pkg/ci/cache/exclusions.go`: `DefaultExcludedPaths` adds `terraform/registry/tls`. Cached
  providers and modules under `terraform/registry` are still cached. `atmos ci cache paths`
  uses the same list.
- `pkg/ci/cache/archive.go`: restore skips entries under the exclusions, so an archive saved by
  an older Atmos version does not write the old certificate and key back to disk. Exclusions
  are matched ignoring letter case on save and restore, so a directory created later in
  another spelling on a case-insensitive volume is still excluded. The matcher
  compares paths in slash form, so the multi-segment `terraform/registry/tls` matches an
  OS-native path (`terraform\registry\tls` on Windows) and the other way around.
- `pkg/terraform/cache/cachepaths`: `RegistryRoot` resolves the configured location (or the
  XDG default) without creating it, and `TLSDir` names the certificate directory. Both the
  registry cache (`backend.go`) and the CI cache use them, so the location rules live in one
  place. The package depends only on `homedir`, `perf` and `xdg`.
- `pkg/ci/cache`: `ExcludedPaths(atmosConfig, root)` resolves the certificate directory from
  the configured location (or the XDG default) and adds it relative to the actual CI cache
  root when it lies under that root, both as written and in canonical form (symlinks resolved,
  each existing component in its on-disk letter case). `ResolveConfig` returns
  `ErrCacheRootInExcludedDir` when `ci.cache.root` is that directory or lies inside it. The default
  `terraform/registry/tls` entry is always kept. An archive saved while the registry cache was
  at a different custom location is not filtered for that old location on restore; delete
  such archives after moving the location.
  `ResolveConfig` stores the result in `Config.Excludes`; archiving, restore and
  `atmos ci cache paths` use `Config.ExcludedPaths()`, which falls back to the defaults.
- `pkg/terraform/cache/tls.go`: regeneration runs under a cross-process lock on
  `tls/proxy.lock` (`pkg/cache.NewFileLockAtPath`), and the cached pair is re-checked after the
  lock is acquired. When the lock cannot be acquired (timeout, or Windows where the cache lock
  is a no-op), regeneration continues without it. The key and certificate are written
  atomically (temp file + rename).
- `pkg/terraform/cache/trust_previous.go`: on macOS and Windows, a replaced certificate is kept
  as `tls/proxy-previous.pem` (certificate only, `0644`). `trust` removes its OS trust entry
  after installing the new certificate and then deletes the file; `untrust` removes the
  previous entry and then the current one. The previous entry is matched by SHA-1 thumbprint
  (the macOS keychain tool's `delete-certificate -Z`, `certutil -delstore`), or by the
  certificate file (the keychain tool's `remove-trusted-cert`, the native Windows remover). Nothing is run when the OS does
  not trust the previous certificate. A removal failure in `trust` only warns and keeps the file.
- Docs: `website/docs/cli/commands/terraform/cache/trust.mdx`,
  `website/docs/cli/commands/terraform/cache/untrust.mdx` and
  `website/docs/cli/configuration/ci/cache.mdx`.

## Validation

- New tests, confirmed failing on the code from `main` and passing with the fix:
  - `TestGenerateAndWriteProxyCert_LimitedToLoopback`: the new certificate has the constraints.
  - `TestProxyCA_OnlyValidatesLoopbackNames`: certificates it signs for `example.com`,
    `registry.terraform.io`, `10.0.0.1` or `127.0.0.2` fail `x509` verification, an intermediate CA
    it signs fails, and the certificate itself and loopback certificates it signs verify.
  - `TestEnsureProxyCert_ReplacesCertWithoutConstraints`: a certificate from an earlier version
    is replaced and the warning names the path and the trust command.
  - `TestDefaultExcludedPaths_*`, `TestArchiveRoot_ExcludesTerraformRegistryTLSDir`,
    `TestExtractToRoot_SkipsDefaultExcludedEntries`.
- Configured location: `TestExcludedPaths_CustomLocationUnderRoot`,
  `TestResolveConfig_ExcludesRelocatedRegistryTLSDir`, `TestCacheResolvedExcludes`,
  `TestExcludedPaths_DefaultLocationUnderOtherCIRoot` and
  `TestExcludedPaths_SymlinkedLocationAddsResolvedPath`, `TestExcludedPaths_UsesOnDiskLetterCase`
  (case-insensitive volumes only), `TestResolveConfig_RejectsRootInsideRegistryTLSDir`,
  `TestArchive_ExcludesTLSDirCreatedLaterInOtherLetterCase` and
  `TestExtractToRoot_SkipsExcludedEntriesInOtherLetterCase` fail
  without the change; `TestExcludedPaths_DefaultLocation` and
  `TestExcludedPaths_CustomLocationOutsideRoot` cover the cases with no extra entry.
- `TestArchiveRoot_DefaultExcludesAuthCaches` and `TestArchiveRoot_ExcludesTerraformRegistryTLSDir`
  read the archive headers before extraction and fail when archiving ignores the exclusions.
- Concurrent regeneration: `TestEnsureProxyCert_ConcurrentRegenerationLeavesMatchingPair`
  (8 goroutines, run with `-race`) fails without the lock;
  `TestEnsureProxyCert_FallsBackWhenLockUnavailable` and
  `TestGenerateAndWriteProxyCert_ReplacesFilesAtomically` fail without the fallback and the
  atomic writes.
- Previous certificate: `TestEnsureProxyCert_KeepsPreviousCertWhenReplaced`,
  `TestInstallTrust_RemovesTrustedPreviousCert` (macOS login and System keychain, Windows
  certutil), `TestInstallTrust_WindowsRemovesPreviousCertNatively`,
  `TestInstallTrust_PreviousCertNotTrustedIsQuietNoop`,
  `TestRemoveTrust_RemovesPreviousThenCurrent` and related tests fail without the change.
- `TestIsUnderPrefix_MatchesAcrossSeparators` covers mixed separators (the backslash literal
  case only runs on Windows). `TestRunCachePaths_JSON_ExcludePathsField` and `_YAML_` decode
  the output and compare OS-native joined paths.
- Other new tests: a TLS handshake with server name `localhost` and `127.0.0.1`, reuse of a
  constrained certificate without a warning, a mismatched key pair, and the warning conditions.
- The existing handshake tests (`TestTrustE2E_*`) pass with the constrained certificate.
- Not tested against the real macOS keychain or Windows root store locally; the trust commands
  are covered through the injected command runner and Windows trust functions.

## Follow-ups

None.

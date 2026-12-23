# Fix: limit the Terraform registry cache certificate to the local proxy

**Date:** 2026-12-23

## Summary

The Terraform registry cache serves its loopback HTTPS proxy with a self-signed certificate
that is its own CA. On macOS and Windows, `atmos terraform cache trust` adds it to the OS trust
store as a root. The certificate had no name constraints and no path length limit, so its key
could sign certificates for any host, and the OS would accept them.

Now the certificate can only sign certificates for the local proxy: `localhost`, `127.0.0.1`
and `::1`. A certificate created by an earlier Atmos version is replaced on the next run, and
Atmos asks the user to run `atmos terraform cache trust` again.

The CI cache also stopped storing the certificate directory. The CI cache archives the whole
Atmos XDG cache root, which included `terraform/registry/tls` with the private key.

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
- `pkg/terraform/cache/cachepaths` (new, no dependencies): holds `terraform/registry` and `tls`
  so `pkg/ci/cache` can refer to them without importing the registry cache package.
  `backend.go` and `tls.go` use these constants.
- `pkg/ci/cache/exclusions.go`: `DefaultExcludedPaths` adds `terraform/registry/tls`. Cached
  providers and modules under `terraform/registry` are still cached. `atmos ci cache paths`
  uses the same list.
- `pkg/ci/cache/archive.go`: restore skips entries under the default exclusions, so an archive
  saved by an older Atmos version does not write the old certificate and key back to disk.
- Docs: `website/docs/cli/commands/terraform/cache/trust.mdx` and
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
- Other new tests: a TLS handshake with server name `localhost` and `127.0.0.1`, reuse of a
  constrained certificate without a warning, a mismatched key pair, and the warning conditions.
- The existing handshake tests (`TestTrustE2E_*`) pass with the constrained certificate.
- Not tested against the real macOS keychain or Windows root store locally.

## Follow-ups

None.

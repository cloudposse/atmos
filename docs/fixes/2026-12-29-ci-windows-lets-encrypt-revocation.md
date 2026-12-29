# Fix: Windows CI can check the revocation of GitHub's new certificate

**Date:** 2026-12-29

## Summary

Windows acceptance tests that clone from GitHub failed on every PR because the CI network allowlist blocked the
host that serves the certificate's revocation list. That host is now allowed for Windows jobs.

## Context

The `TestLiveGitHubCanary_*VendorPull` tests failed with `CRYPT_E_REVOCATION_OFFLINE`. Git on Windows checks
whether a server certificate was revoked before it connects, and stops when it cannot download the list.

`github.com` now presents a Let's Encrypt certificate, issued on 2026-12-27. Its revocation list is at
`http://ye2.c.lencr.org/128.crl`. The `windows-services` group allowed only the Sectigo revocation hosts.

Let's Encrypt uses a separate host for each issuing certificate (`ye2`, `ye`, `x2` and `x1` in the current
`github.com` chain) and changes issuers over time, so the entry is a wildcard. The lists are served over HTTP.

## Changes

- `.github/allowlist.yaml`: added `*.c.lencr.org:80` to `windows-services`. Linux and macOS jobs are unaffected.

## Validation

- Read the certificate chains of `github.com`, `api.github.com`, `codeload.github.com` and
  `raw.githubusercontent.com`: every revocation list URL is on a `*.c.lencr.org` host over HTTP.
- `node --test .github/actions/harden-runner/runtime/*.test.cjs` passes.
- With the entry, all 10 Windows acceptance shards pass in CI. The runner's firewall log shows the revocation hosts
  being allowed in shard 9, where `TestLiveGitHubCanary_AuthenticatedVendorPull` had failed.
- On the same day, three PRs and two merge queue runs without the entry failed shards 2 and 9 with
  `CRYPT_E_REVOCATION_OFFLINE`.

## Follow-ups

- Open PRs must merge `main` after this lands. Rerunning their existing CI runs keeps the old allowlist.

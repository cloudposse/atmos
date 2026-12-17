# Fix: Native identities can receive `github/oidc` workload tokens

**Date:** 2026-12-09

## Summary

Chains from the built-in `github/oidc` provider to a native (plugin) identity failed with
`ErrInvalidCredentialCodec` before the identity's `Authenticate` RPC, because the plugin credential registry
had no encoder for `types.OIDCCredentials` (issue #3855). This fix adds a versioned `workload-jwt/v1`
credential contract, encodes the GitHub workload token into it, and lets native identities opt in with
`accepts: [workload-jwt/v1]`. `oidc/v1` keeps its OAuth requirements unchanged.

## Context

- `github/oidc` returns `types.OIDCCredentials` (a JWT plus the audience it was requested for).
- The only OIDC-shaped contract, `oidc/v1`, describes an OAuth session and requires `client_id`,
  `access_token`, `token_type` and `access_token_expires_at`, none of which a workload token has. Faking
  them, or weakening `oidc/v1`, would send credentials to identities that were not designed for them.
- Chain validation had no static contract for `github/oidc`, so the mismatch only surfaced at runtime.

Design and contract details: `docs/prd/plugins/workload-jwt-credential-contract.md`.

## Changes

- `pkg/auth/types/credential_contract.go`: new `WorkloadJWTContract = "workload-jwt/v1"`.
- `pkg/plugin/credential/workload_jwt.go` (new): codec for `workload-jwt/v1`.
  - Encoding checks that the token is three base64url parts with a JSON object header and claims set,
    reads `iss`, `sub`, `aud` and `exp` by exact claim name (`exp` may be an integer or a float), requires
    the requested audience to be one of the token's `aud` values, sets `expires_at` to `exp`, and marks
    `token` sensitive.
  - Decoding validates the closed field set, that `issuer`/`subject`/`audience` match the token, that
    `expires_at` equals `exp`, and that the token is not expired; it returns `types.OIDCCredentials`, so plugin
    providers that produce `workload-jwt/v1` also feed built-in identities.
  - Every rejection wraps `ErrPluginProtocol` with a fixed reason that never contains the token or claims.
- `pkg/auth/types/github_oidc_credentials.go`: `GetExpiration` reads `exp` by its exact name and accepts a
  floating-point value, so a decoded credential keeps the lifetime the codec accepted. An absent or zero `exp`
  still means no expiration; an out-of-range one is an error, so `IsExpired` fails closed.
- `pkg/plugin/credential/registry.go`: registers the decoder and the `*types.OIDCCredentials` encoder. `Encode`
  still requires the identity to accept the contract exactly, so identities that accept only `oidc/v1` never
  receive the token.
- `pkg/auth/providers/github/credential_contract.go` (new): `github/oidc` declares it produces
  `workload-jwt/v1`, so incompatible chains fail at validation time with a clear message.
- `pkg/auth/identities/aws/credential_contract.go`: `aws/assume-role` declares `workload-jwt/v1` in addition to
  `aws/v1` (it already uses workload tokens with `AssumeRoleWithWebIdentity`), keeping existing
  `github/oidc` to `aws/assume-role` chains valid.
- `website/docs/cli/configuration/plugins.mdx`: new "Credential contracts" section with an example identity
  that accepts `workload-jwt/v1`.

## Validation

- `go test ./pkg/auth/... ./pkg/plugin/...` passed; `go vet` on the changed packages and `gofumpt -l` on the
  changed files were clean. Coverage of `pkg/plugin/credential` is 97.3%, with every new codec function at
  91.7% to 100%.
- New tests:
  - `pkg/plugin/credential/workload_jwt_test.go`: encode/decode round trip, audience lists, malformed,
    expired and expiration-less tokens, missing/wrong audience, missing claims, accepted-contract routing,
    `oidc/v1` still strict, inconsistent envelopes, unsupported types fail closed, and no secret in errors.
  - `pkg/plugin/adapter/auth/workload_jwt_test.go`: the token reaches a native identity through the real plugin
    transport; an identity that accepts only `oidc/v1` fails before its plugin is called.
  - `pkg/auth/manager_credential_contract_test.go`: chain validation for `github/oidc` to `aws/assume-role`, to
    a native identity accepting `workload-jwt/v1`, and to one accepting only `oidc/v1`.
- Updated `pkg/auth/identities/aws/credential_prompt_test.go` for the new accepted contract list.
- `cd website && pnpm run build` passed (includes the new blog post and roadmap milestone).
- `golangci-lint` was not run locally; CI is the first lint pass.

## Follow-ups

None.

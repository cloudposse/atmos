# PRD: `workload-jwt/v1` credential contract

**Status:** Implemented (issue #3855)

## Problem

Native authentication identities receive upstream credentials as versioned envelopes. The built-in
`github/oidc` provider returns a workload identity token (`types.OIDCCredentials`: a JWT and the audience it
was requested for), but no contract described that credential. The registry had no encoder for the type, so
any native identity downstream of `github/oidc` failed with `ErrInvalidCredentialCodec` before its
`Authenticate` RPC.

The existing `oidc/v1` contract does not fit. It describes an OAuth session from an interactive sign-in and
requires `issuer`, `subject`, `client_id`, `access_token`, `token_type` and `access_token_expires_at`. A
workload token has none of the OAuth fields. Filling them with invented values would misrepresent the
credential, and weakening `oidc/v1` would let every `oidc/v1` consumer receive credentials it was not
designed for.

## Goals

- A versioned contract for workload identity tokens that a native identity, such as an OpenBao JWT auth
  identity, can opt into.
- The built-in `github/oidc` credential encodes into it with its real audience and lifetime.
- `oidc/v1` keeps its OAuth requirements unchanged.
- Unsupported credential types and unaccepted contracts stay fail-closed.
- Diagnostics never contain the token or its claims.

## Non-goals

- Verifying the JWT signature. Atmos has no trust configuration for the issuer; the consuming broker
  verifies the token, as it would for any bearer token presented to it.
- Changing how `github/oidc` obtains tokens.
- A contract for other workload token shapes (SPIFFE SVIDs, Kubernetes projected tokens with extra
  bindings). They can define their own versioned contracts.

## Contract

Name: `workload-jwt/v1`. The envelope uses the common `{type, expires_at, data, sensitive_keys}` shape.

| `data` field | Requirement |
|---|---|
| `token` | Required. A compact JWS: exactly three non-empty base64url parts, whose header and payload are JSON objects. Always sensitive. |
| `audience` | Required. The audience the token was requested for. Must be one of the token's `aud` values (`aud` may be a string or a list of strings). |
| `issuer` | Required. Equal to the token's `iss` claim. |
| `subject` | Required. Equal to the token's `sub` claim. |

Rules:

- No other `data` fields are allowed, so the contract cannot grow silently; a new field needs `v2`.
- The token must carry `iss`, `sub`, `aud` and a positive numeric `exp`. A token without `exp` is rejected:
  a credential without a lifetime cannot be cached or bounded.
- Claims are read by their exact names: a differently cased claim such as `EXP` neither replaces nor
  satisfies a registered one. `exp` may be an integer or a floating-point NumericDate (`4102444800` or
  `4102444800.0`); fractional seconds are dropped.
- `expires_at` equals the token's `exp` (second precision). The envelope cannot extend the token's life,
  and cannot shorten it either, because the token itself stays valid until `exp`.
- An expired token or envelope is rejected.
- Values follow the common string credential limits (no NUL bytes, at most 1 MiB).

Atmos reads `issuer`, `subject` and the lifetime from the token's claims, so an identity can route on them
without parsing the JWT, but they are only as trustworthy as the token, which the broker verifies.

## Behavior

- **Encoding.** `types.OIDCCredentials` encodes to `workload-jwt/v1`. `Encode` then validates the envelope
  with the decoder and requires the identity to list `workload-jwt/v1` in `accepts`. An identity that
  accepts only `oidc/v1` never receives the token.
- **Decoding.** A `workload-jwt/v1` envelope, for example from a native provider plugin, decodes to
  `types.OIDCCredentials`. Built-in identities that consume workload tokens therefore work with plugin
  providers too.
- **Static chain validation.** `github/oidc` declares that it produces `workload-jwt/v1`, so a chain to a
  native identity that does not accept it fails before authentication with
  `<identity> does not accept workload-jwt/v1 credentials`. `aws/assume-role` declares that it accepts
  `workload-jwt/v1` in addition to `aws/v1`, because it already exchanges workload tokens with
  `AssumeRoleWithWebIdentity`; existing `github/oidc` to `aws/assume-role` chains keep validating.
- **Diagnostics.** Rejections wrap `ErrPluginProtocol` with a fixed reason, such as
  `workload-jwt/v1 audience is not one of the token's aud values`. No reason includes the token, a claim
  value or the audience.

## Compatibility

- `oidc/v1` is unchanged.
- Identities that do not list `workload-jwt/v1` behave as before: the token is not sent to them.
- Chains from `github/oidc` to native identities that never worked (they failed with
  `ErrInvalidCredentialCodec` at runtime) now fail earlier with a clearer message, or work when the identity
  accepts `workload-jwt/v1`.

## Testing

- `pkg/plugin/credential/workload_jwt_test.go`: encoding of the built-in credential, audience lists, expired,
  malformed (not a JWT, five parts, empty signature, non-base64url and non-JSON payloads) and
  expiration-less tokens (no, zero, out-of-range and non-numeric `exp`), missing and wrong audiences,
  missing `iss`/`sub`, exact accepted-contract routing, `oidc/v1` still rejecting a workload token,
  inconsistent envelopes (unknown or non-string fields, mismatched issuer/subject/audience, extended or
  shortened lifetime), unsupported types, and that no error contains the token or its claims.
- `pkg/plugin/adapter/auth/workload_jwt_test.go`: a native identity receives the token through the real
  plugin transport with its audience, subject, lifetime and sensitivity; an identity that accepts only
  `oidc/v1` fails before its plugin is called.
- `pkg/auth/manager_credential_contract_test.go`: chain validation for `github/oidc` to `aws/assume-role`,
  to a native identity that accepts `workload-jwt/v1`, and to one that accepts only `oidc/v1`.

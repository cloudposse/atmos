# Fix: Kubernetes emulator endpoint was reported with the `http` scheme

**Date:** 2026-11-29

## Summary

`atmos emulator up` reported a Kubernetes emulator at `http://127.0.0.1:<port>`. K3s accepts TLS only
on that port, so the reported URL returned HTTP 400. The `!emulator <ref> url` and
`!emulator <ref> endpoint` values had the same scheme. Both now use `https` for a Kubernetes target.
The problem was reported against Atmos 1.235.0 and confirmed on a running cluster, where the emulator
identity supplied the correct `https` URL and an authenticated `/readyz` returned `ok`.

## Context

The `up` message and the `!emulator` function both built the URL with a fixed `http` scheme. That is
right for every target except `kubernetes`, whose primary port is the API server. The kubeconfig that
the emulator identity harvests already used `https`, so cluster access through the identity worked
and only the reported URL was wrong.

## Changes

- The endpoint now knows the scheme its target serves: `https` for `kubernetes`, `http` otherwise.
- `atmos emulator up` and the `endpoint`/`url` keys of `!emulator` use that scheme.
- The docs state the scheme rule and point to the emulator identity or the `kubeconfig` key for
  cluster access, because the API URL alone carries no credentials.
- Targets that build their own SDK environment (AWS, Vault, Git, 1Password) are unchanged.

## Validation

- New tests cover the `up` message and the `endpoint`/`url` keys for a Kubernetes target, a plain HTTP
  target, and an endpoint with no bound port.
- `go test ./pkg/emulator/... ./pkg/component/emulator/...`: passed.
- Not validated: `atmos emulator up` against a real K3s emulator with the rebuilt binary.

## Follow-ups

- A `!emulator <k3s> url` value that a stack consumed as `http://...` changes to `https://...`. The
  old value could not reach the API server, so no working configuration depends on it.

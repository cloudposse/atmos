# Fix: An inherited `KUBECONFIG` won over the emulator identity

**Date:** 2026-11-29

## Summary

A `kubernetes/emulator` identity appended its kubeconfig to an existing `KUBECONFIG`. Kubernetes
clients read the current context from the first file in that list, so a shell that exported
`KUBECONFIG` for another cluster kept that cluster selected, even with `--identity` naming the
emulator identity. A deployment could reach the wrong cluster. The emulator kubeconfig now goes first.
The problem was reported against Atmos 1.235.0 with a reproduction: `kubectl config current-context`
returned the inherited context, and returned the emulator's `default` context only with `KUBECONFIG`
cleared.

## Context

`KUBECONFIG` is a list of files that clients merge. For the current context, and for any cluster, user
or context name defined in more than one file, the first file wins. K3s names its cluster, user and
context `default`, so an earlier file that also defines `default` hid the emulator's entries entirely.
Appending was deliberate and a unit test asserted it. The intent, keeping the caller's other contexts
available, does not require the inherited file to be first.

## Changes

- The emulator identity puts its kubeconfig first in `KUBECONFIG`. Inherited entries follow it, each
  listed once.
- The unit test that asserted the append order now asserts the new order. New tests cover the
  list helper and the case with no inherited `KUBECONFIG`.
- The emulator docs describe the ordering.

## Validation

- `go test ./pkg/auth/identities/emulator/...`: passed.
- Not validated: `kubectl config current-context` through the rebuilt binary with an inherited
  `KUBECONFIG` and a running K3s emulator.

## Later change: EKS, AKS and GKE integrations

**Date:** 2026-12-08

The integrations had the same ordering. The auth manager appended each integration's `KUBECONFIG` and
`KUBE_CONFIG_PATH` after any inherited value, so an exported `KUBECONFIG` for another cluster could
stay selected under an identity whose integration targets a real cluster. `docs/prd/eks-kubeconfig.md`
and `docs/prd/kubernetes-identity.md` specified the append order.

- The integrations' kubeconfig paths now go ahead of the inherited ones. Several integrations under
  one identity keep their configuration order among themselves. Each path appears once.
- Both PRDs now specify this order and the reason for it. The EKS tutorial describes it.
- No edition gate was added. The earlier order could select the wrong cluster, so it is treated as a
  defect, not as a default to preserve.
- Behaviour change: a user who exports `KUBECONFIG` and runs under an identity with a Kubernetes
  integration now gets the integration's current context. Their other contexts stay in the list.
- `go test ./pkg/auth/...`: passed. Not validated against a real EKS, AKS or GKE cluster.

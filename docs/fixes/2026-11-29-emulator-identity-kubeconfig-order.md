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

## Later change: edition gate and a fixed order among integrations

**Date:** 2026-12-08

Review found three problems with the change above.

- **No edition gate.** The integrations' order is long-standing documented behavior, so projects
  pinned to an earlier edition must keep it. The order is now the `auth.integrations.kubeconfig_order`
  behavior transition (2026-12-08). Earlier pins keep the inherited paths first. Unpinned projects and
  later pins put the integrations' paths first. An invalid pin is an error. The auth manager reads the
  pin from `AuthConfig.Edition`, which config loading copies from the top-level `edition`. This
  replaces the "No edition gate was added" item above.
- **Order among integrations was random.** The linked integrations came from a map, so two
  integrations with separate kubeconfig files could put either file first. They are now sorted by
  integration name. This replaces "configuration order" above.
- **Shared kubeconfig file.** Two identities that write to the same kubeconfig file share its current
  context, so a cached `auth exec` under one identity can get the context of the other. This is the
  same with no inherited `KUBECONFIG`, and it is not changed here. The PRD and the EKS tutorial now
  state it and the remedy (a `kubeconfig.path` per cluster, or a context selected by name). A change
  that binds the context to the identity is recorded in the backlog.
- The emulator identity's order is not gated. The emulator identity shipped in 1.235.0, and with the
  inherited file first it could not select its own cluster.
- Tests cover the manager entry point with two integrations: both orders, the boundary dates, an
  unpinned project, an invalid pin, and the sorted order.
- `go test ./pkg/auth/... ./pkg/edition/... ./pkg/config/...`: see the commit for results. Not
  validated against a real EKS, AKS or GKE cluster.

## Later change: edition pin on the component auth path

**Date:** 2026-12-10

Review found that the edition gate did not reach the component auth path.

- **Symptom.** A project pinned to an edition before 2026-12-08 still got the integrations' paths
  ahead of an inherited `KUBECONFIG` for component commands and for hook steps that run as an
  identity.
- **Cause.** These paths decode the component's `auth` section from its map form. The pin in
  `AuthConfig.Edition` has no serialized field, so the decoded config had an empty pin, which reads
  as an unpinned project.
- **Fix.** `RestoreComponentAuthMetadata` copies the project's `edition` into the decoded config. The
  Terraform pre-hook, the hook step identity and the git hook call it before they create an auth
  manager.
- **Tests.** One test sends an auth config through the same map round trip and through the pre-hook
  decode, and checks both orders. One test checks the hook step decode.
- **Documentation.** The journal entry now states the shared-file limit. The EKS tutorial states that
  the output of `atmos auth env` holds the integrations' paths only, while `auth exec` and
  `auth shell` keep the inherited paths. The hooks page and the hooks skill state that a dry run
  authenticates a step identity before the freshness check, and that only a skip for existing images
  is reported.
- `go test ./pkg/auth/... ./pkg/hooks/... ./pkg/edition/...`: see the commit for results. Not
  validated against a real EKS, AKS or GKE cluster.

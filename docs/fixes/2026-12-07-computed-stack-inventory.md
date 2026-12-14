# Fix: Standalone Starlark inspection and lifecycle commands use the same computed stacks

**Date:** 2026-12-07

## Summary

A script can inspect a component, then plan or deploy it through a bound method,
a named command wrapper, or raw Atmos arguments. Each of those calls uses the
stack configuration declared by the script.

## Context

A field fixture declared six replicas in Starlark and one on disk. A global
flag before the command caused a successful deploy of one replica. Inspection
also reported one even when the subsequent plan used six. Other fixtures
exposed intermittent manifest collisions, import failures in superseded disk
stacks, and a run callback that lost its execution context inside a worker.

## Changes

- Resolve command paths from the registered CLI tree, including global flags.
  Pass the computed inventory to the four stack lifecycle verbs and to
  `describe component`, `describe stacks`, `list instances`, and `stack get`.
- Require revision-backed stacks for Git affected comparisons.
- Skip explicitly replaced manifests before resolving their imports. Preserve
  independent stacks and imports, including siblings in a multi-stack HCL file.
- Choose a vacant path for virtual manifest identity so an authored
  `.atmos-script/prod.yaml` can still be loaded or imported.
- Propagate the run callback's context to parallel tasks. Document the constructor,
  selectors, inspection commands, and callback scope in the
  [standalone scripting guide](../../website/docs/automation/standalone-cli-apps.mdx)
  and [bundled Starlark skill](../../agent-skills/skills/atmos-starlark/SKILL.md).

## Validation

- The local Terraform fixture wrote six replicas on a prefixed raw deploy.
  A named destroy cleared the outputs. It used the local backend and zero
  managed resources.
- The field fixtures verified eight consecutive successful collision cases,
  inventory reads, both flag positions, the shadowed import, and the parallel
  callback. A cross-stack plan ran the disk-backed dependency before the
  computed consumer.
- Race-enabled Go tests covered the command catalog, Starlark runtime and
  standard library. Focused loader and stack selection tests passed three times
  under the race detector.

## Follow-ups

Revision-backed discovery of Starlark declarations remains in the
[Starlark stack definitions PRD](../prd/starlark-stack-definitions.md).

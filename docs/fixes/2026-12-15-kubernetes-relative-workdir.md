# Fix: Resolve the default Kubernetes manifest directory once

**Date:** 2026-12-15

## Summary

Default manifest loading uses the selected component root once.

## Context

A relative root doubled when the path loader joined it a second time. A stale manifest at that nested location could become the entire render.

## Changes

Use a dot relative to the selected root and skip nested workdir trees during recursive discovery. Explicit paths still use the normal traversal checks.

## Validation

Regression coverage includes `TestManifestRelativeWorkdir`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos kubernetes render demo -s dev` and `atmos kubernetes render demo -s dev` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

Relative and absolute renders returned both the YAML and nested JSON objects on first and repeat use. Injecting a third object under the doubled path reproduced the stale render on main. Both reruns with the fix excluded it.

## Follow-ups

None.

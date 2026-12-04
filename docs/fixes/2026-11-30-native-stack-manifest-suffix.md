# Fix: Recognize native HCL stack manifests by their Atmos suffix

**Date:** 2026-11-30

## Summary

Within configured stack paths, native HCL manifests use the `.atmos.hcl` suffix.

## Context

A broad HCL glob previously selected a neighboring `terragrunt.hcl` as an Atmos stack. An unnamed native manifest also retained its file extension in its stack address.

## Changes

Discovery and local import globs filter HCL matches by the full suffix. Extensionless imports can resolve a native catalog after the existing YAML candidates. The logical name of an unnamed `edge.atmos.hcl` stack is `edge`.

## Validation

Ran focused manifest, import, configuration and execution tests. Validated a mixed directory containing Terragrunt, generic HCL and Atmos manifests using a freshly built CLI. Listed its stacks and selected `edge` by name. Its component inherited the expected CIDR from a wildcard catalog import containing both Atmos and unrelated HCL files.

## Follow-ups

None.

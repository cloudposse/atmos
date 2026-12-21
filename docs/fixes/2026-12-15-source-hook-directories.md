# Fix: Run component hooks in the selected source directory

**Date:** 2026-12-15

## Summary

Before and after hooks use the source chosen by the component executor.

## Context

Helm and Kubernetes hooks looked in the local component directory even after successful provisioning.

## Changes

Use the shared source target and subdirectory resolver for sourced Helm, Kubernetes and CloudFormation components. Preserve local fallback and the existing step working_directory rules.

Resolve the shared source target after provisioning when workdirs are disabled. This keeps the executor and hooks on the same metadata or settings override even when a local directory already exists.

Apply the configured source subdirectory to shared destinations too. A missing subdirectory is allowed for a dry run and rejected during execution.

A shared checkout already includes the component name. Only an explicit `metadata.source_subdir` selects a deeper path, including in dry runs.

## Validation

Regression coverage includes `TestComponentPathSelectedSource` and `TestApplyDefaultWorkingDirectory`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos helm template demo -s dev` and `atmos kubernetes render demo -s dev` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

Both hooks recorded the selected source on first and repeated runs with absent and stale local directories. With edition 2026-12-02 they recorded the explicit working directory.

TestSharedSourceSelectsOverride covers both override locations for Helm and Kubernetes with stale local inputs.

TestSharedSourceSelectsOverride verifies the selected module under both metadata and settings overrides, including missing and present subdirectories.

## Follow-ups

None.

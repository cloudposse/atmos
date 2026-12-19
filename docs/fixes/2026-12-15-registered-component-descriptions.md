# Fix: Describe command-defined components consistently

**Date:** 2026-12-15

## Summary

Stack and component descriptions include component kinds declared by custom commands.

## Context

Instance listing registered the commands but description could omit them or fail to find a named component.

## Changes

Register declared command kinds before description and use the canonical and registered kinds for presence checks and fallback resolution.

## Validation

Regression coverage includes `TestComponentKindDeclaredCommand`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos describe stacks --format json` and `atmos describe component demo-example -s dev --format json` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

Both descriptions agreed with `atmos list instances -f json` and `atmos example demo-example -s dev`. The command printed four replicas. A Starlark stack with an unrelated Terraform sibling retained its source pin after export and reload in both formats.

## Follow-ups

None.

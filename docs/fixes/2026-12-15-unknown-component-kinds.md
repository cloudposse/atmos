# Fix: Report unknown component kinds before inventory filtering

**Date:** 2026-12-15

## Summary

Validation and inventory report unrecognized kinds with the stack name.

## Context

A misspelled kind could disappear from a plan even while a neighboring component was planned successfully.

## Changes

Check the resolved component keys against the canonical and registered kinds before selecting inventory entries. Registration is independent of support for a particular lifecycle operation.

Validate kinds in the component package using the caller’s registration list. Count all validated declarations when deciding whether a stack is empty, including explicitly requested extra kinds.

## Validation

`TestDescribeStacksExplicitUnregisteredKind` checks rejection by default and explicit inclusion without a built-in sibling.

Regression coverage includes `TestComponentKindUnknownInventory`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos validate stacks` and `atmos stack plan -s dev --all --dry-run` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

With a Terraform sibling, validation, `atmos list instances -f json` and planning rejected `terrafrom`. The registered example remained visible and planning reported its unsupported operation. Testing an isolated typo exposed an earlier empty-stack filter. The additional `TestComponentKindUnknownOnly` case covers that path.

## Follow-ups

None.

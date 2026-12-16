# Fix: List sources across resolved component kinds

**Date:** 2026-12-15

## Summary

Global source listings include resolved sources for CloudFormation and other registered kinds.

## Context

The global listing used a fixed set of three kinds, so even a source shown by a provider-specific command could disappear.

## Changes

Enumerate the resolved component sections and retain the existing source extraction, filtering and sorting.

## Validation

Regression coverage includes `TestSourceInventoryResolvedKinds` and `TestExtractAllSourcesFromStack_Sorting`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos list sources -f json` and `atmos list sources demo-cloudformation -s dev -f json` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

The nine-kind fixture returned all nine pinned sources, including the command-defined example. A separate CloudFormation fixture returned the same component and pin in filtered and unfiltered output as `atmos aws cloudformation source list -s dev -f json`.

## Follow-ups

None.

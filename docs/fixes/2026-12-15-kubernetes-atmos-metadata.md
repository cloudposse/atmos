# Fix: Keep internal Atmos metadata out of Kubernetes renders

**Date:** 2026-12-15

## Summary

Recursive discovery excludes internal Atmos directories.

## Context

A fetched component contains .atmos/metadata.json, which is valid JSON but has no Kubernetes object kind.

## Changes

Prune .atmos directories while walking manifests. Retain user metadata.json files outside that directory.

## Validation

Regression coverage includes `TestManifestDiscoveryExcludesAtmosMetadata`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos kubernetes render demo -s dev` and `atmos kubernetes render demo -s dev` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

The absolute source control failed on the generated metadata on main. With the fix it rendered both user objects while the metadata remained on disk.

## Follow-ups

None.

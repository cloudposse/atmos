# Fix: Explain the Terramate inventory boundary

**Date:** 2026-11-30

## Summary

Atmos reports the selected component, stack and operation when Terramate rejects execution or a state lookup.

## Context

The plugin returned an unstructured gRPC error. A CLI user saw only a generic plugin failure.

## Changes

Return the SDK’s structured failure with a workflow hint. The migration guide describes when stack attributes evaluate functions. Plugin tests check the reason for invalid imports and duplicate stack declarations.

## Validation

Ran plugin vet and race tests. Ran the plugin-authored test through Atmos against a local Git project. A literal watched filename selected the imported VPC, its lookalike selected nothing, and a separate component’s ordinary wildcard selected that component. Verified the rendered diagnostics for plan, output and a cross-stack state lookup.

## Follow-ups

None.

# Fix: Preserve literal plugin watches and identify failing imports

**Date:** 2026-11-30

## Summary

A plugin can report a file such as `shared/env[1].yaml` as a literal dependency. Atmos matches the exact file, while an authored glob or a plugin glob continues to select files by pattern.

## Context

Discovery flattened file, directory and glob sources into strings. A bracket in a filename triggered pattern matching and could silently omit the affected component. Shared import errors also directed unrelated providers to Terragrunt files.

## Changes

Preserve ambiguous literal file and directory paths using a `literal` entry in the existing dependency lists. Use the changed-file index for exact files and recursive directory matches. Keep scalar entries for ordinary paths and patterns. Empty-import errors include the URI and provider name. Conflicting imports identify the component and sources.

## Validation

Ran schema round-trip, discovery adapter, dependency matching and Stack Adapter tests. A real Git comparison selected a Terramate stack when its watched bracketed filename changed, skipped a lookalike, and selected a separate component for a matching wildcard.

## Follow-ups

None.

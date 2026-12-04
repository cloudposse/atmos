# Fix: Load standalone configuration fragments outside Git

**Date:** 2026-12-04

## Summary

Running Atmos from a non-Git home directory now loads configuration from `~/.atmos.d/` without a top-level `atmos.yaml`.

## Context

When discovery found no base config file, Atmos loaded built-in defaults and looked for fragments only if it found a Git root. A command defined in the working directory’s `.atmos.d/` could therefore disappear from the CLI.

## Changes

The fallback now loads `atmos.d/` and `.atmos.d/` from the working directory over the built-in defaults. When a distinct Git root exists, its fragments load first. Config candidate discovery and effective-file reporting also include standalone fragments. The [discovery PRD](../prd/git-root-discovery-default-behavior.md) documents the home-directory case.

## Validation

`go test ./pkg/config -count=1` passed. The regression test ran from a temporary non-Git home, loaded a stack setting from `.atmos.d/stacks.yaml`, and found the fragment in both candidate and effective config file lists.

## Follow-ups

None.

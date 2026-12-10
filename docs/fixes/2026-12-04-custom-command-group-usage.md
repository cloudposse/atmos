# Fix: Show standard usage for bare custom command groups

**Date:** 2026-12-04

## Summary

Invoking a custom group such as `atmos secrets` now shows which subcommand is required, lists the choices, and suggests `atmos secrets --help`.

## Context

A custom group with children and no positional arguments, steps, or default subcommand printed a numbered list and exited with status 1. Its pre-run handler bypassed the usage renderer that built-in groups use.

## Changes

The custom group handler now calls the shared incorrect-usage renderer. Groups with steps or a default subcommand retain their execution behavior. The [help PRD](../prd/help-system-architecture.md) describes the group-only case.

## Validation

The targeted custom-command and default-subcommand tests passed. A built CLI invoked with `atmos secrets` printed the usage message, both registered children (`report` and `scan`), and the help hint on stderr, then exited with status 1.

## Follow-ups

None.

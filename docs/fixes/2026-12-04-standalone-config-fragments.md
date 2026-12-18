# Fix: Load standalone configuration fragments outside Git

**Date:** 2026-12-04

## Summary

Running Atmos from a non-Git home directory now loads configuration from `~/.atmos.d/` without a top-level `atmos.yaml`.

## Context

When discovery found no base config file, Atmos loaded built-in defaults and looked for fragments only if it found a Git root. A command defined in the working directory’s `.atmos.d/` could therefore disappear from the CLI.

## Changes

The fallback now loads `atmos.d/` and `.atmos.d/` from the working directory over the built-in defaults. When a distinct Git root exists, its fragments load first. Config candidate discovery and effective-file reporting also include standalone fragments. The [discovery PRD](../prd/git-root-discovery-default-behavior.md) documents the home-directory case.

The new lookup is the `config.standalone_fragments` behavior transition in the edition journal (2026-12-05). Projects pinned to an earlier edition keep the previous Git-root-only fallback, so a fragment that changes a setting such as `stacks.base_path` cannot take effect after an upgrade despite the pin. The pin must come from `--edition`, `ATMOS_EDITION`, or a Git-root fragment: a pin declared in a working-directory fragment is read only after that fragment loads.

LoadConfig records whether the working directory's fragments loaded, and effective-file reporting uses that record rather than the final edition, which such a fragment may have set. Candidate discovery does not parse configuration, so it selects the path from `--edition` and `ATMOS_EDITION` only. When the earlier pin is declared only in a Git-root fragment, candidate discovery still lists the working directory's fragments that the loader skips.

## Validation

`go test ./pkg/config ./pkg/edition -count=1` passed. The regression test ran from a temporary non-Git home, loaded a stack setting from `.atmos.d/stacks.yaml`, and found the fragment in both candidate and effective config file lists.

Edition tests cover unpinned projects, a pin one day before the transition, the transition date itself, month-rounded and invalid pins, a pin declared in a Git-root fragment, a pin declared in a working-directory fragment, and Git subdirectories where the working directory's fragments override the Git root's under the new behavior only.

## Follow-ups

None.

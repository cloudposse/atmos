# Fix: Generate a runnable Atlantis demo project

**Date:** 2026-11-28

## Summary

Running `atmos atlantis build-all` in `examples/demo-atlantis` now generates one project named `demo-hello` and both files its Terraform workflow consumes.

## Context

The demo's stack manifest was empty, so the generated configuration contained `projects: []`. The project template omitted the workflow name and put its approval requirement under `autoplan`. The workflow and the generator also used different varfile names. On Windows, generated project directories contained backslashes.

## Changes

The demo now binds the `hello` component to the `demo` stack. The generated workflow uses the local backend and JSON varfile for that project and saves its plan to Atlantis's `$PLANFILE` for approval and apply. The generator uses forward slashes in the repository path, and the demo recording shows the resulting project.

## Validation

Reproduced the empty project list on the base revision. Ran the generator tests and the demo cast validator. The CLI test generated all three files, ran Terraform with local state, changed the varfile after planning, and verified that applying the saved plan still produced `Hello from Atlantis (demo)`.

## Follow-ups

None.

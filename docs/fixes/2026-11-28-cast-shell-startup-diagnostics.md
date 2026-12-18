# Fix: Report the shell's startup error when a cast loses its terminal

**Date:** 2026-11-28

## Summary

When the shell exits during a scripted keystroke, the cast recorder reports the shell's exit status and final output.

## Context

A macOS acceptance test started a shell that printed a diagnostic and exited with status 3. The terminal rejected a write before the reader captured the diagnostic, so the recorder reported a generic input/output error. [Failing CI run](https://github.com/cloudposse/atmos/actions/runs/46199457932/job/141151978468)

## Changes

On a failed terminal write, the recorder gives the output reader time to drain and the shell time to exit. It quotes the last two non-empty lines so earlier commands cannot hide the final diagnostic. If the shell keeps running, cleanup still kills and reaps it after a bounded wait.

## Validation

The asciicast package passed with the Go race detector on macOS. Regression tests cover both text and key input, delayed shell diagnostics, and cleanup when the shell remains alive.

## Follow-ups

None.

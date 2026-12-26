# Fix: Recover deleted files from a verified local migration

**Date:** 2026-12-18

## Summary

Guided migration can recreate deleted component and stack files in the same Atmos project after a fresh review.

## Context

Replacement previously needed to read the old backend file to find the verified local state. Deleting both generated folders made recovery fail even when the earlier state and migration records still existed. Stopping after rehearsal could also replace the verified checkpoint before adoption was approved.

## Changes

- Derive the old state path from verified choices and check the corresponding state record, receipt, lock and snapshot bytes.
- Include the absence of a generated file in the review and create it exclusively. Confirm remaining generated files before replacing them and retain the previous state.
- Keep the verified checkpoint through review and rehearsal. Explain recreation in the consent prompt.
- Stop before rehearsal when the HCP source snapshot cannot be verified. If the original and destination share a directory, keep the original Terraform initialization available for the read-only source check.

## Validation

- Reproduced the original error in a private copy using the native CLI and a read-only HCP source.
- Recovered both deleted folders in a private copy and verified that previous snapshots remained byte-identical. An independent Atmos plan selected OpenTofu and reported zero changes with both keyed nested module instances present.
- Declined adoption after rehearsal and confirmed the verified checkpoint and missing folders stayed as they were. A modified backend was rejected.
- Passed the migration Go suites with the guided engine test enabled, the Terraform and OpenTofu integration suite with local and Floci destinations, and focused lint. Combined migration statement coverage reached 90.2%.

## Follow-ups

An interruption while publishing multiple generated files can still require manual recovery from the retained state and records. This pass covered local evaluation recovery.

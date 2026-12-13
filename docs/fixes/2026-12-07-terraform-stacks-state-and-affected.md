# Fix: Terraform Stacks output reads and provider lockfile changes

**Date:** 2026-12-07

## Summary

Components imported through `tfdeploy://` and `tfcomponent://` can consume
outputs from a producer with an explicit Terraform workspace. Changing a Stack
root’s `.terraform.lock.hcl` also selects its instances in `atmos describe affected`.

## Context

A consumer could fail after the producer had already applied successfully.
Preparation checked an output under the consumer’s environment even though
Atmos reads that output from the producer’s state. Separately, discovery
omitted the root lockfile that preparation uses to select provider versions,
so a lockfile-only commit could skip CI plans.

## Changes

- The Stack Adapter marks host-resolved outputs on individual dependency edges.
  Atmos validates the corresponding state reference and uses the producer’s
  workspace for the read. Provider-resolved outputs retain their state identity
  check, including when both readers use the same producer.
- Discovery registers the root lockfile as a file dependency for each instance
  in that root, including when the file does not yet exist.
- The plugin integration fixture now gives the producer and consumer distinct
  workspaces and reads the resulting output through YAML and native HCL.

## Validation

Local Terraform and OpenTofu runs applied the producer, planned the consumer
in a separate CLI invocation, applied the full stack, and destroyed it. Both
import schemes passed with a shared custom workspace. A separate run placed the
producer and consumer in distinct workspaces and verified each state file.

Git comparisons for lockfile creation, update, and deletion each selected the
three instances sharing the root. Changing a second root’s lockfile selected
only its own instance. Regression tests cover provider-managed reads of the same
producer and changes to which party reads an output during rediscovery.

## Follow-ups

None for these two fixes.

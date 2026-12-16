# Fix: Honor Ansible sources on first use

**Date:** 2026-12-15

## Summary

Ansible now resolves the configured source and provision options before running the playbook.

## Context

Stack processing discarded both fields. A missing directory failed early, while a stale local directory could supply an unrelated playbook.

## Changes

Include Ansible in source extraction and merging. Resolve the source destination before generating files, pass an absolute variable file in the selected directory and allow an unfetched target during dry runs.

Check locked and abstract metadata and validation policies before writing files. Require matching source URI and version in shared Ansible provenance before reuse. Preserve unmarked or mismatched directories and suggest isolated workdirs.

Fingerprint the redacted source and its query so URI pins remain distinct. Reject legacy shared markers without a fingerprint because their original query cannot be verified. Serialize automatic and explicit publication with playbook execution. Stage the checkout and required provenance together before publishing either.

## Validation

Regression coverage includes `TestComponentKindAnsibleSource` and `TestResolveComponentPathSourcedDryRun`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos ansible playbook demo -s dev --dry-run` and `atmos ansible playbook demo -s dev` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

Ansible Core 2.22.1 ran the pinned localhost playbook twice and printed the supplied application name, version and port. A stale local playbook remained unchanged. Dry runs created no checkout. The same playbook ran with an explicit working directory and with workdir provisioning disabled.

TestDeniedPlaybookLeavesDestinationUnchanged and TestSharedPlaybookRequiresMatchingSource cover rejected operations, unmarked directories, matching provenance and changed URI or version.

TestPlaybookQueryFingerprint checks changed refs, legacy markers and credential redaction. TestPlaybookTargetWaitsForExecution checks lock cancellation and reuse. TestPlaybookMarkerFailureLeavesNoCheckout checks that a conflicting .atmos file cannot leave a partial checkout.

## Follow-ups

None.

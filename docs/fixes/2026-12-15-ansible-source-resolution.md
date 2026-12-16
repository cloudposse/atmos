# Fix: Honor Ansible sources on first use

**Date:** 2026-12-15

## Summary

Ansible now resolves the configured source and provision options before running the playbook.

## Context

Stack processing discarded both fields. A missing directory failed early, while a stale local directory could supply an unrelated playbook.

## Changes

Include Ansible in source extraction and merging. Resolve the source destination before generating files, keep the private variables directory outside the full checkout and allow an unfetched target during dry runs.

Check locked and abstract metadata and validation policies before writing files. Require matching source URI and version in shared Ansible provenance before reuse. Preserve unmarked or mismatched directories and suggest isolated workdirs.

Compare the redacted address separately and fingerprint only public revision selectors so rotated credentials stay out of the receipt. Reject legacy shared markers without a fingerprint because their original query cannot be verified. Serialize automatic and explicit publication with playbook execution. Stage the checkout and required provenance together before publishing either.

Register the shared pull command under Ansible. For an explicit `atmos ansible source pull demo -s dev --force` on a matching legacy shared checkout, retain the private rollback directory beside the checkout and report its path. Move colliding files there before installing replacements. Preserve unrelated files and exclude them from the new inventory. On failure restore originals and remove only empty directories created by the transaction.

Reject unknown or malformed query fields before shared publication and reuse. Compare file selectors and omit credential parameters. Move the old shared marker or isolated workdir metadata out before changing code and install its replacement last. The runner checks the selected playbook against the downloaded file inventory so a removed playbook cannot run from leftover local content.

Remove the installed receipt before rollback and retain the backup on failure. Check entry playbooks in isolated workdirs too. Record a redacted Ansible workdir address and bind reuse to public revision parameters and file filters. Require an explicit refresh of older shared receipts.

For a forced legacy isolated refresh, validate the owner and source, move the complete checkout to a private backup and install a clean staged tree. Reject downloaded ownership receipts before writing metadata. Use a private temporary variables directory outside the checkout.

## Validation

`TestPlaybookIsolatedLegacyMigration`, `TestPlaybookWorkdirRefusesAmbiguousOwner` and `TestPlaybookIsolatedInstallRollback` cover filtered replacement, recovery and refusal. `TestPlaybookRejectsDownloadedReceipts` checks both layouts. `TestPrivatePlaybookVariables` checks collision avoidance and cleanup on success, failure and cancellation.


`TestPlaybookRollbackBlockedReceipt` checks both receipt types when removal fails. `TestPlaybookIsolatedInventory` rejects stale entries. `TestPlaybookFilteredCallers` and `TestPlaybookSharedFilterIdentity` cover different stack selections and older shared markers. `TestPlaybookWorkdirSelection` and `TestPlaybookLegacyWorkdirRefresh` check credential redaction, revision changes and provider compatibility.


`TestSharedSelectorRejectedBeforePublication` checks automatic and forced pulls against fresh and existing destinations, including marker preservation and diagnostic redaction.

`TestPlaybookWorkdirReceiptInvalidDuringRefresh` verifies that interrupted workdir publication cannot reuse the previous marker and a handled failure restores it. `TestPlaybookPublicationErrors` checks filesystem error classification.

`TestPlaybookReceiptInvalidDuringRefresh` checks the interval after installing code and before publishing receipts. `TestPlaybookRemovedFromPin` verifies that a local playbook absent from the new revision stays on disk and cannot run.

`TestPlaybookLegacyForce` checks recovery of edited bytes and permissions, a repeated pull and local-only content. `TestPlaybookLegacyFailure`, `TestPlaybookLegacyRejectsOtherOrigin` and `TestPlaybookCancelledPublication` exercise backup failure, rollback, mismatched or absent markers and cancellation.

`TestAnsibleSourcePullMounted` checks the CLI route and force flag. Regression coverage includes `TestComponentKindAnsibleSource` and `TestResolveComponentPathSourcedDryRun`.

The offline integration build with #3908 (Go 1.27.1) ran matched YAML and native HCL controls using `atmos ansible playbook demo -s dev --dry-run` and `atmos ansible playbook demo -s dev` with a local Git source pinned to `fdd00bd44b67e407f7287c91ac4b585c3547fd14`.

Ansible Core 2.22.1 ran the pinned localhost playbook twice and printed the supplied application name, version and port. A stale local playbook remained unchanged. Dry runs created no checkout. The same playbook ran with an explicit working directory and with workdir provisioning disabled.

TestDeniedPlaybookLeavesDestinationUnchanged and TestSharedPlaybookRequiresMatchingSource cover rejected operations, unmarked directories, matching provenance and changed URI or version.

TestPlaybookQueryFingerprint checks changed refs, legacy markers and credential redaction. TestPlaybookTargetWaitsForExecution checks lock cancellation and reuse. TestPlaybookMarkerFailureLeavesNoCheckout checks that a conflicting .atmos file cannot leave a partial checkout.

TestPlaybookLockedOwnership covers interrupted publication. TestPlaybookPullSelection verifies pin and filter checks on repeat pulls. TestSourcedGenerationPreflight protects downloaded files while allowing new files. TestPlaybookDirectoryParity and TestPlaybookDirectoryRollback cover empty directories and authored Terraform fixtures.

## Follow-ups

Audit existing workdir metadata writers, readers and legacy credentials across the remaining providers.

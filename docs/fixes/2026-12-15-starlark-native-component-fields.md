# Fix: Preserve native component fields in Starlark stacks and shared exports

**Date:** 2026-12-15

## Summary

Starlark can declare the registered `aws/cloudformation` kind and pass native runner options as named arguments. Adding another parent to a stack no longer drops an explicitly declared source or workdir when a processor omits those sections.

## Context

The identifier check rejected every slash. The constructor lacked options needed to render a Helm chart or load Kubernetes manifests. Shared export projected only resolved sections, so a second, unrelated parent could remove an Ansible source pin.

## Changes

Allow the exact CloudFormation kind while retaining the existing name checks. Validate and copy native fields for Helm, Kubernetes, container, emulator and CloudFormation components. Share that field list with export. Prefer resolved source and provision sections and retain authored sections when resolution omits them.

The storefront example also looks up the directory comparison utility on the executable search path so the symlink guard works without a fixed binary location.

## Validation

Before the change, constructor tests rejected the new arguments and the mixed-parent test lost Ansible settings in both formats. The focused tests passed after the change. Offline CLI checks pulled a pinned Git template, rendered it twice and verified the fetched files against the older commit. Fresh YAML-only and HCL-only projects provisioned it on first render. Helm rendered three replicas and Kubernetes rendered inline, YAML and nested JSON objects. Container build ran only in dry-run mode. Both storefront verbs accepted the example directory and its symlink and rejected a different directory.

## Follow-ups

Native Ansible source resolution is tracked separately. Preserving the exported declaration does not enable fetching in a runner that ignores it.

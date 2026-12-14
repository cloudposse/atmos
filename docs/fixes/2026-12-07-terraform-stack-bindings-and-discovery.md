# Fix: Terraform stack adapter bindings, discovery, and affected comparisons

**Date:** 2026-12-07

## Summary

Atmos can inspect adapter components with typed secret inputs and compare deployments before their first apply. Adapter inputs also follow component inheritance and configured template delimiters.

## Context

Importing a Terraform component can bind a typed input to an Atmos variable, a template, or an output from another component. Inspection previously tried to convert a masked secret into the declared input type. Affected comparisons could try to fetch an upstream output even when neither revision had been deployed.

## Changes

- Inspection preserves the mask on a typed secret input. Ordinary inputs still undergo type conversion.
- File-local references and deferred input conversion honor the effective template delimiters, including component overrides.
- Bindings use merged component settings. A child can override one inherited binding and retain the others.
- Affected comparisons compare adapter-generated output references across revisions without fetching state. Explicitly authored state lookups continue to follow the command’s function-processing flags.
- The configuration schema requires a `literal` key in the object form of a dependency path.
- Import diagnostics identify the authored URI and unsupported field. Using a deployment selector on a component import points the user to `tfdeploy://`.
- The discovery guide explains that a matching file selects its directory. Excluding a single file can still select the directory through a sibling. Excluding the directory removes it from automatic discovery. [Terraform HCL stacks](../../website/docs/components/terraform/hcl-stacks.mdx)

## Validation

Race-enabled regressions cover masked boolean inputs, custom delimiters, inherited overrides, dependency paths, and import diagnostics. On a local fixture with no deployed state, comparing against the same revision returned zero affected instances. Comparing against the changed revision returned both components in all three stacks. A CLI fixture also verified that excluding a deployment directory preserved the explicitly imported stack.

## Follow-ups

The affected comparison covers configuration changes to generated references. Detecting drift in deployed output values requires inspecting the infrastructure separately.

# Terramate stack inventory for Atmos

**Status** — Experimental provider in the `cloudposse/terramate` plugin. [Provider implementation](../../plugins/terramate/provider.go) · [Setup guide](../../plugins/terramate/README.md)

## Goal

Let a team inventory an existing Terramate project with `atmos list instances` and inspect its stack metadata with `atmos describe component`. Each selected directory containing a Terramate stack contributes one Atmos Terraform component instance. The team continues to generate code and operate its infrastructure through its existing Terramate workflow.

## Discovery and explicit placement

Enable `components.terraform.terramate.enabled`. To scan automatically, enable `discovery.enabled` on that provider and configure project-relative discovery paths. Load the project with Terramate’s Go configuration package and filter the returned stack directories. Terramate recognizes both `.tm.hcl` and `.tm` files. The conventional filename is `stack.tm.hcl`. Directories containing only globals or generator declarations contribute no instances.

For `live/prod/vpc/stack.tm.hcl`, the directory basename supplies the component name `vpc`. The parent path supplies the stack name `live-prod`, with slashes replaced by hyphens. Use `terramate` as the stack name for a top-level directory and `root` as the component name for a project-root declaration. Preserve the Terramate display name and ID as metadata so changing a display name leaves the Atmos address stable.

To place that same instance into an existing Atmos stack, import its directory:

```yaml
name: production
import:
  - terramate://live/prod/vpc
```

The component is now addressable as `vpc -s production`. Explicit imports work with scanning disabled and suppress the duplicate automatic entry when scanning is enabled. Both YAML and [native Atmos HCL manifests](native-atmos-hcl.md) use the existing import pipeline.

## Execution boundary

Expose the directory and declared static `name`, `description`, `id`, and `tags` under `settings.terramate`. Also expose tags as `metadata.tags` for Atmos filtering. Terramate handles project parsing and imports. Inventory does not run generators or scripts. Reject execution and state access for these instances.

Any future execution proposal must establish how Atmos verifies generated files and selects the existing backend and workspace. An imported stack name alone cannot establish state ownership. Orchestration also requires distinct handling for ordering (`before` and `after`), run selection (`wants` and `wanted_by`), and change detection (`watch` maps to Atmos `dependencies.files`). None of these declarations identifies an output to read. [Terramate stack configuration](https://terramate.io/docs/cli/stacks/configuration) · [Code generation](https://terramate.io/docs/cli/code-generation)

## Acceptance criteria

1. Discover a stack in a conventionally named or custom `*.tm.hcl` file. Honor configured path filters and ignore directories with no stack declaration.
2. Import the directory as `production/vpc`, inspect its original Terramate ID and tags, and list it exactly once.
3. Diagnose duplicate stack blocks in a directory, conflicting Atmos addresses, and an explicit import that selects no stack.
4. Reject plan and state requests before accessing a backend. A native Atmos HCL discovery glob must skip Terramate files even when both dialects share a directory.

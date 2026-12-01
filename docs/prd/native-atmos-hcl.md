# Native HCL stack manifests for Atmos

**Status** — Experimental implementation in Atmos core. [Manifest decoder](../../pkg/stack/manifest/hcl.go) · [Stack configuration guide](../../website/docs/stacks/stacks.mdx)

## Goal

Let a team author Atmos stacks in HCL while continuing to use its existing component catalog, imports, and stack commands. A team's choice of manifest syntax should preserve the resolved component configuration, stack identity, and backend selection. Native HCL applies across Atmos component types and requires no plugin.

## Authoring experience

A team with a shared YAML catalog can declare two environments in one file:

```hcl
# stacks/deploy/environments.atmos.hcl
stack "dev" {
  import = ["catalog/search.yaml"]
  vars { stage = "dev" }
}

stack "production" {
  import = ["catalog/search.yaml"]
  vars { stage = "prod" }
}
```

Add `"deploy/**/*.atmos.hcl"` to `stacks.included_paths` alongside the project's YAML patterns. The two blocks create distinct logical stacks. An operator can select `production` with `-s production` even though its file is named `environments.atmos.hcl`. This design carries forward named stacks, multiple declarations per file, and mixed-format imports from the [stack loader prototype](https://github.com/cloudposse/atmos/tree/6ef899855019b924ad09522a84f8a077881a25d6/pkg/stack/loader).

## Loading and compatibility

- Decode attributes and nested blocks into the existing Atmos manifest structure. For example, a `component "search"` block under `components { terraform { … } }` contributes `components.terraform.search`.
- Accept one bare manifest body, one anonymous `stack` block, or one or more named stacks. When a file declares multiple stacks, require a distinct name for each. A local catalog import must resolve to one manifest.
- Support YAML importing HCL and HCL importing YAML. Pass decoded imports, including provider URIs, through the existing resolver. A native `production` stack importing `tfdeploy://payments` with `deployment = "prod"` should resolve identically to the equivalent YAML import when Stack Adapter is enabled. [Terraform Stacks adapter PRD](terraform-stacks.md)
- Evaluate documented pure HCL functions during parsing. Carry `atmos::` calls into the existing stack evaluation pipeline as native tagged values. Preserve source filenames and declaration positions for duplicate names, schema diagnostics, and import provenance.
- Scope native discovery to configured stack paths. Recognize only `*.atmos.hcl` as native HCL manifests, including when a discovery or local import glob matches other HCL files.

## Acceptance criteria

1. List and describe two distinctly named stacks from one file and resolve each stack's own variables.
2. Resolve imports in both directions between HCL and YAML, including component overrides. Selecting the same logical stack through either syntax yields the same configuration.
3. Report a duplicate name with both HCL source locations. Report an ambiguous import of a multi-stack file before merging it.
4. Validate a native HCL stack that imports an Atmos-managed Terraform Stacks deployment. An ordered apply, output read, and destroy must use the selected stack's component state.

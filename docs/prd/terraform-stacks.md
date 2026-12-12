# Terraform Stacks support in Stack Adapter

**Status** — Experimental implementation in [plugins/stack-adapter](../../plugins/stack-adapter/README.md). The requirements below describe the release target. See the package README for the executable subset and ownership settings.

## Plugin scope

Ship **Stack Adapter** as the separately versioned Atmos plugin `cloudposse/stack-adapter`. Its first supported format is HashiCorp Terraform Stacks HCL. One installation provides automatic discovery and both import schemes, `tfcomponent://` and `tfdeploy://`.

This PRD covers the Terraform Stacks providers in Stack Adapter. The [native Atmos HCL PRD](native-atmos-hcl.md) defines the manifest format in core. Terragrunt retains its existing plugin package.

## Initial release

Teams can keep component and deployment declarations in Terraform Stacks HCL and operate the resulting instances through the existing Atmos Terraform workflow. Parity means that an HCL-backed instance has the same command scope, state ownership, and output lookup behavior as an equivalent YAML-backed instance.

Under automatic discovery, map each deployment in `.tfdeploy.hcl` to an Atmos stack. Within it, map each supported component in `.tfcomponent.hcl` to a Terraform component instance. Bind deployment inputs to Stack variables, then evaluate each component's inputs in that context. Reuse the [component plugin contracts](plugins/extensions/component-engines.md) for discovery, validation, and preparation. The first executable subset should cover module sources that can already run as Atmos roots and provider configurations the preparation step can faithfully supply. Report unsupported expressions or provider bindings at their HCL source locations before execution.

## Automatic discovery

With the plugin enabled, users can opt into scanning configured project-relative paths for Terraform Stack roots. Honor discovery include and exclude paths. Treat each directory containing Stack declarations as a separate root and read all its `.tfcomponent.hcl` and `.tfdeploy.hcl` files together. File names within the directory have no bearing on instance names.

For example, a root declaring deployments `dev` and `prod` and components `vpc` and `app` contributes four instances to `atmos list instances`. Users can inspect `atmos describe component app -s prod` without creating a YAML manifest. If distinct roots claim the same stack and component name, report both source locations and let users place the deployments explicitly.

## Import into an existing Atmos stack

Support the top-level YAML `import` list, following the [Terragrunt import and override rules](../../website/docs/migration/terragrunt.mdx#import-units-into-a-stack). Both proposed schemes take a project-relative Stack root directory and read declarations across files in that directory.

### Import a deployment with `tfdeploy://`

Select a named deployment and reuse its HCL input bindings.

```yaml
# stacks/production.yaml
import:
  - path: tfdeploy://infrastructure/payments
    deployment: prod
```

This brings every component of the HCL `prod` deployment into the importing Atmos stack. HCL binds inputs using `prod`; Atmos commands, inter-component references, and state lookups use the importing stack's resolved name. Accept the short string form `- tfdeploy://infrastructure/payments` when the root declares exactly one deployment. An ambiguous or unknown selection must identify the root and list its available deployment names. The implementation must carry the selector through import processing and include it in import cache identity.

### Import component declarations with `tfcomponent://`

Treat the component configuration as a reusable catalog. Import every component declaration in the directory into the current Atmos stack. A component-only root needs no deployment file. When deployment files are present, this import leaves their inputs and discovered names alone.

```yaml
# stacks/sandbox.yaml
import:
  - path: tfcomponent://infrastructure/payments
    inputs:
      cidr: 10.30.0.0/16
```

Here the proposed import-level `inputs` map binds Stack variables before component input expressions are evaluated. In the example below, only `network` receives `cidr` directly. The `app` component reads its sibling's output in the importing stack. Apply HCL variable defaults for omitted inputs and diagnose missing required bindings by name. Allow the string form when defaults suffice. Include the scheme and input bindings in import cache identity. YAML component overrides still merge over the resulting component configuration.

### Shared import behavior

Explicit imports work with automatic discovery disabled and can select paths excluded from scanning. A deployment selected through `tfdeploy://` appears under its importing stack name. Suppress its automatic entry while retaining other discovered deployments from the same root. Apply the same rules when the URI originates in an imported catalog or mixin. Deep-merge same-name YAML component overrides over the imported component. If distinct HCL sources contribute the same component to the same stack, report both origins. Discovery and import only establish configuration; both follow the same execution ownership and state rules below.

## Worked example

Assume two local modules that use no external providers. The `network` module accepts `cidr` and exports `cidr`. The `app` module accepts `network_cidr`. Both HCL files live under `infrastructure/payments/`.

```hcl
# main.tfcomponent.hcl
variable "cidr" {
  type = string
}

component "network" {
  source = "./modules/network"
  inputs = { cidr = var.cidr }
}

component "app" {
  source = "./modules/app"
  inputs = { network_cidr = component.network.cidr }
}
```

```hcl
# environments.tfdeploy.hcl
deployment "dev" {
  inputs = { cidr = "10.10.0.0/16" }
}

deployment "prod" {
  inputs = { cidr = "10.20.0.0/16" }
}
```

Discovery yields `dev/network`, `dev/app`, `prod/network`, and `prod/app` (stack/component). The discovered `prod` stack has the following **conceptual YAML equivalent** for its inputs. Module preparation, backend selection, and dependency ordering are omitted from this illustration.

```yaml
components:
  terraform:
    network:
      vars:
        cidr: 10.20.0.0/16
    app:
      vars:
        network_cidr: !terraform.state network .cidr
```

With Atmos execution and separate component state destinations configured, apply `network -s prod` first. Planning `app -s prod` then reads the applied network output from `prod`. If the `tfdeploy://` example above is used in an Atmos stack named `production`, the same components become `production/network` and `production/app`. They retain the HCL `prod` input values and the lookup resolves in `production`. Discovery still exposes the two `dev` instances.

## State and dependencies

Each Atmos-managed component instance uses its own configured backend state location and workspace selection. Planning, applying, or destroying one component targets only that instance. Preserve the existing distinction between a state lookup and a CLI output lookup, including stack selection, identity, and sensitive output handling.

For a supported reference such as `component.vpc.id`, record the dependency on the VPC instance and resolve the value from its applied output when preparing the consumer. If the output is unavailable on the first run, identify the producer and output in the diagnostic. A later consumer plan can proceed after the producer applies.

### Component dependency graph

Build edges from HCL expressions during discovery, before reading state. A reference to `component.network.cidr` contributes a dependency on `network` and an output lookup during preparation. An explicit `depends_on = [component.network]` contributes only the ordering edge. Track references through supported locals and provider configurations. Deduplicate edges when both forms reference the same producer. [Terraform component reference](https://developer.hashicorp.com/terraform/language/block/stack/tfcomponent/component)

Identify each graph node by its final Atmos stack and component. For discovery this gives `prod/network → prod/app`; after import into `production` it gives `production/network → production/app`. A literal inherited Stack variable adds no component edge. Keep dependencies from effective HCL expressions together with explicit Atmos dependencies after YAML merge, and expose the combined graph through [Atmos component dependencies](../../website/docs/stacks/dependencies/components.mdx) for bulk ordering, affected analysis, and dependent inspection. Terraform or OpenTofu still owns the resource graph within each component.

Validate missing producers, cycles, and unsupported dynamic targets before running infrastructure commands for the selected graph. Include the component chain and source locations. Verify graph inspection works with empty state, a renamed import resolves both endpoints locally, an explicit ordering-only edge performs no output read, and bulk operations honor producer-first apply and consumer-first destroy. A single-component plan keeps its existing scope.

## HCP Terraform and OpenTofu

Discovery is read-only. Require explicit selection of Atmos execution and a component state destination before planning or applying. A deployment already managed by HCP keeps HCP as its execution and state owner. HCP stores all components of a deployment together and exposes a sanitized state view. Reading its HCL alone cannot establish ownership or migrate its resources. HCP run delegation and state migration are separate proposals. [HCP Stack state](https://developer.hashicorp.com/terraform/cloud-docs/stacks/state)

For Atmos-managed deployments, use the configured Terraform or OpenTofu binary. Atmos interprets the Stack declarations and the selected engine runs each compatible component module. Surface requirements for HCP-issued identities, secret stores, or rollout rules before executing an affected deployment.

## Initial release limitations

| Area | User-visible limitation |
| --- | --- |
| Plan and apply scope | Each command operates on component state. A bulk run can order components, but each component plans and applies separately. A downstream failure can leave earlier components applied. |
| Output timing | A cross-component reference reads the last applied output. On first deployment the producer must publish that output before the consumer can plan. If both change, a consumer plan made before the producer applies can use a stale value. Re-plan the consumer after the producer applies. |
| Existing HCP deployments | Discovery and YAML imports provide configuration visibility only. They cannot determine from HCL whether resources are already managed, carry over HCP state, or authorize Atmos to apply. HCP stores state per deployment, while this design uses state per component. Switching an existing deployment to Atmos requires a separate migration. |
| HCP services | HCP identity tokens, secret stores, deployment groups and approval rules require platform services. Published outputs and upstream inputs also have cross-Stack lifecycle behavior. An affected deployment needs an actionable diagnostic before local execution; silently dropping these declarations could change credentials, approvals, or rollout behavior. |
| Module and language compatibility | A module must run as an Atmos root with the selected engine and provider bindings. Child-module assumptions, provider aliases, version constraints, and Terraform-specific features can prevent execution with Terraform or OpenTofu. The executable subset must be documented and tested. Successfully parsing HCL establishes syntax only. |
| Imports and state identity | The importing stack name participates in lookup and may affect backend keys or workspace selection. Moving a deployment from discovery into a differently named stack can select empty state. Conversely, two imports with a fixed backend key can point at the same state. An import neither copies nor moves state; verify the resolved backend and workspace before changing an existing placement. |

### Compatibility questions before release

Specify how discovery handles component and deployment instances expanded with `for_each`, including keys that cannot be resolved during discovery. Define the supported expressions, provider mappings, and lifecycle declarations such as `removed`. For unsupported constructs, identify the declaration and source location and explain which operation is affected. An incomplete expansion must never look like a complete runnable inventory.

## Release acceptance

- Discover two components across two deployments and describe each instance with its resolved deployment inputs.
- Import one deployment from a multi-deployment root into an existing YAML stack with discovery disabled. Verify its HCL inputs, YAML overrides, and sibling dependency lookups under the importing stack name. Enable discovery and verify the imported deployment appears once and its sibling deployment is still discovered. Cover the single-deployment shorthand, ambiguous selectors, discovery filters, and conflicting sources.
- Import a component-only directory containing two declarations split across files. Verify both instances receive their mapped inputs, required bindings are diagnosed, and sibling references resolve in the importing stack. Repeat with deployment files present and verify the component import leaves discovered deployments visible.
- Apply a producer, read its outputs from an existing YAML consumer using both `!terraform.state` and `!terraform.output`, and verify that a consumer in another deployment selects its own producer. Exercise an HCL consumer reading an existing Atmos component through an Atmos override.
- Verify independent state locations and confirm that destroying one component leaves its sibling and the other deployment intact.
- Run the same fresh-deployment fixture with Terraform and OpenTofu. Verify that discovery of an HCP-owned deployment creates no state and that a local apply is refused.

## Future option for grouped deployment

Explore generating one root module for an explicitly selected group of components. Native module references could carry planned values across the group before any component has applied. The group would own one state location and one plan, apply, and destroy boundary. Before proposing this mode for existing stacks, specify output addressing for existing callers, handling of lookups during Atmos configuration evaluation, compatibility of component modules as children, and a migration path for existing state. This is a separate deployment model beyond the initial release.

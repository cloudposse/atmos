# HCL Actions for Atmos components

**Status** — Draft proposal for the optional `cloudposse/hcl-actions` plugin.

The [Component Actions PRD](component-commands.md) defines the built-in Atmos CLI, catalog, and YAML and Starlark action sources. This optional plugin extends that catalog with actions from HCL.

## Product goal

A component author can ship a day-two operation, such as rebuilding a search index, alongside the component implementation that owns it. An operator can discover the operation, see whether it supports a preview, and run it against one named component in one Atmos stack. The stack selects the same component configuration and execution identity the operator uses for ordinary commands for that component type.

Expose sidecar commands under `atmos <component-type> actions` for built-in and custom types. Only the Terraform component type contributes Terraform provider action addresses. Its CLI remains `atmos terraform actions` for both Terraform and OpenTofu engines. Keep the plugin independent of Stack Adapter. A component defined in YAML and an Atmos-managed component imported through `tfdeploy://` or `tfcomponent://` should have the same action interface. The first release targets on-demand operations. [Stack Adapter PRD](terraform-stacks.md)

## Operator experience

```shell
atmos helmfile actions list search -s dev
atmos helmfile actions run search reindex -s dev
atmos terraform actions list search -s dev
atmos terraform actions plan search reindex -s dev
atmos terraform actions run search reindex -s dev
```

| Command | Required behavior |
| --- | --- |
| `list` | Resolve the component, then show action name, implementation, description, and preview availability. Listing must work without initializing a backend, starting a provider, or running a script. |
| `plan` | Run the declared script preview or delegate to Terraform's targeted action plan. If a script has no preview, report that and exit before running anything. |
| `run` | Execute the selected action once for the specified component and stack. Propagate cancellation, diagnostics, and exit status to the caller. |

Action names are local to the component. Two components may both expose `reindex`. Never register a global CLI command per action. A missing action should report the selected component and stack and identify available names.

## Authoring a portable action

Place one or more `*.atmos.hcl` files in the selected component’s resolved implementation directory. Only Atmos reads these files. The proposed v1 schema accepts literal argument lists. Relative executable paths resolve from the component workdir. The script and its dependencies must be available there.

```hcl
# components/helmfile/search/actions.atmos.hcl
command "reindex" {
  description  = "Rebuild the search index"
  argv         = ["./scripts/reindex"]
  preview_argv = ["./scripts/reindex", "--dry-run"]
}
```

For the Helmfile component above, `plan search reindex` calls the preview and `run search reindex` calls the main command. The author is responsible for the preview script's behavior. Preserve argument boundaries and use the existing Atmos identity and environment handling. Execute scripts only on explicit invocation. A failed or interrupted operation may already have caused an external side effect, so the plugin must not retry it automatically.

## Invoking a provider-defined action

A provider supplies an action **type**. A Terraform root module can configure an **instance** of it using an action block. The plugin should discover directly invocable, statically named instances in the selected root's native HCL files. For example, a Terraform-backed search component could configure this AWS provider action:

```hcl
# components/terraform/search/actions.tf
action "aws_lambda_invoke" "reindex" {
  config {
    function_name = var.reindex_function_name
  }
}
```

The instance has the address `action.aws_lambda_invoke.reindex`. Accept the full address and allow `reindex` when it resolves uniquely. For an ambiguous short name, show the candidate addresses and source locations. Duplicate sidecar command names are configuration errors, including collisions with component-local YAML and Starlark commands. The two examples above are alternative implementations of the same operation.

For a supported Terraform version (1.14+) and provider, route `plan` and `run` through the existing Atmos Terraform plan and apply paths, passing the selected address as one `-invoke=<address>` argument. This preserves the prepared module, variable bindings, provider aliases, backend, workspace, and apply approval. Terraform evaluates the configuration and invokes the provider. Dynamic instances, child-module discovery, and actions requiring a resource lifecycle caller are outside the v1 invocation subset. Identify unsupported declarations as such rather than advertising them as runnable. [Terraform action invocation](https://developer.hashicorp.com/terraform/language/invoke-actions)

The plan change detector must count planned action invocations before deciding that a plan has no changes. When the selected action is the only planned operation, `plan` must show it and `run` must proceed to the usual apply approval.

## Compatibility and state ownership

| Configuration | First-release behavior |
| --- | --- |
| Script command in `*.atmos.hcl` | Atmos can execute the script for any component type with a resolved implementation directory. Portability also depends on the script and its tools. |
| Provider action in `.tf` with Terraform | Delegate targeted plan and apply to the selected Terraform binary. Surface engine or provider capability errors. |
| Provider action or `lifecycle.action_trigger` in a file loaded by OpenTofu | OpenTofu currently rejects these constructs during configuration loading, even on an ordinary plan. Report the compatibility issue for provider action invocations. |
| Provider operation declared solely in `*.atmos.hcl` | Deferred. The sidecar keeps Terraform-specific syntax out of a shared module, but neither engine reads it as a configured provider action. |

Do not silently switch an OpenTofu component to Terraform. Direct provider execution would require an executor that configures the intended provider and implements its planning and invocation protocol. That is a separate design decision. Generated Terraform roots, resource lifecycle triggers, and full Terraform Actions parity are outside v1. [OpenTofu feature request](https://github.com/opentofu/opentofu/issues/3309)

Apply the component's existing execution ownership checks to both script and provider invocations, including previews. A discovery-only deployment may expose inventory. Attempting to execute an action for it must identify the ownership restriction before invoking a process. Native HCP Terraform Stack deployments run actions through lifecycle triggers in HCP. An imported deployment name grants no authority to run locally against HCP-owned infrastructure. [Terraform Stack action requirements](https://developer.hashicorp.com/terraform/language/invoke-actions)

Action invocation targets one component. It introduces no action state file, synthetic Terraform output, or new component DAG edge. Existing Atmos state lookups retain their backend and workspace semantics. The plugin does not run upstream components or automatically invoke actions during a normal plan, apply, or destroy.

## Implementation boundary

HCL Actions implements the proposed core action-source contract. Its discovery response identifies each declaration and whether it supports preview. For a selected sidecar command it supplies the literal argument list for preview or run. For a provider action it supplies a Terraform action address. Core dispatches both using the resolved component context and retains control of ownership checks and interactive approval. Existing plugin command exports register top-level CLI trees. Implementation requires an action-source capability through which the package can contribute to the built-in catalog. [Current command extension contract](plugins/extensions/commands.md)

Discover files in the resolved component root only. Read metadata before execution preparation so inventory remains available for discovery-only instances. Report invalid HCL and duplicate declarations with filenames and source ranges. Scope sidecar expressions to literal command metadata in v1. A future expression language would need explicit rules for stack variables, sensitive values, and evaluation timing.

## Release acceptance

1. With the plugin enabled, a Helmfile component can discover, preview and run a sidecar command with no Terraform installation. Discovery ignores Terraform provider declarations for this type. The same sidecar is discoverable and runnable in a YAML-defined component under both engines and in an Atmos-managed Stack Adapter component. Listing performs no execution or backend initialization.
2. A script fixture records the selected working directory and argument boundaries. Preview runs only the preview command. A missing preview, unknown action, or ownership restriction leaves the fixture untouched.
3. With a compatible Terraform binary and a test provider, create a plan containing one action invocation and no resource or output changes. A targeted plan shows the action without invoking it. An approved run invokes the selected action once with the selected stack's inputs. Declining approval invokes it zero times.
4. An OpenTofu component containing only a sidecar and portable module code still passes ordinary OpenTofu validation. Attempting a provider invocation with OpenTofu produces a capability diagnostic and never launches Terraform as a fallback.
5. Duplicate names, ambiguous addresses, unsupported instance shapes, process failure, and cancellation produce actionable diagnostics or exit status. A failed action is never automatically replayed.

The review decision is whether a later release should execute provider operations defined entirely in a sidecar for OpenTofu-backed components. Evaluate that separately against a real provider operation, including how to resolve provider aliases, credentials, and configuration, and what a truthful preview would require.

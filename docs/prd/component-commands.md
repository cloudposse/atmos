# Component Actions in Atmos Core

**Status** — Draft proposal for Atmos core. The first release covers built-in and custom component types.

A *component action* is a named operation on a component instance in a stack. Atmos core provides the CLI, discovers component-local YAML and Starlark custom commands as built-in action sources, and dispatches the selected action. A plugin can contribute additional actions through the same interface.

## Product goal

A component author can ship the commands that make sense for that component. For example, a search service might expose `reindex` and `index-name`. A team consuming the component in five stacks should get those commands in all five without copying definitions into its project-wide `atmos.yaml`. Each invocation uses the selected stack's instance of the component.

Build on two existing authoring interfaces. YAML custom commands already describe flags, arguments and steps. Standalone Starlark programs already declare a CLI with `cli.command`. The new capability is to discover either form beside a component and bind it to that component's resolved stack context. [YAML custom command example](../../examples/custom-commands/atmos.yaml) · [Standalone Starlark example](../../examples/starlark-script/capacity.star)

## Operator interface

Use the component type’s command namespace, `atmos <component-type> actions`. For example, a Helmfile component and a Terraform component expose the same discovery and invocation interface.

```shell
atmos helmfile actions list search -s dev
atmos helmfile actions run search index-name -s dev
atmos terraform actions list search -s dev
atmos terraform actions run search index-name -s dev
atmos terraform actions run search batch-size -s dev -- --shards 4
```

The namespace selects the component type. The first positional argument selects an instance of that type in the stack. The next selects a command from that component. Arguments after `--` belong to the selected command and retain their original boundaries. Command-specific help must be available before running any steps, for example with `-- --help`. Another component can define a different `index-name`. A project-wide custom command of the same name keeps its existing invocation.

## Authoring and discovery

Propose a dedicated directory in the resolved component implementation:

```text
components/helmfile/search/
  helmfile.yaml
  .atmos/commands/
    operations.yaml
    batch-size.star
```

**YAML.** Discover the entries in the file's existing `commands:` list by their declared names. One file may publish several commands. Use the existing custom-command parser, flag validation, templates and step executor. The host supplies the component binding that a project-level command normally obtains from its component and stack arguments.

```yaml
# .atmos/commands/operations.yaml
commands:
  - name: index-name
    description: Print the configured search index name
    steps:
      - type: script
        interpreter: starlark
        script: |
          ui.info(ctx.component["vars"]["index_name"])
```

**Starlark.** A standalone file publishes one command using its filename stem. It can define typed flags, arguments and validation with the existing `cli.command` interface. It needs no YAML wrapper. The proposed host binding also makes the selected component context available to the handler.

```python
# .atmos/commands/batch-size.star
def main(args, flags):
    ui.info(str(ctx.component["vars"]["batch_per_shard"] * flags["shards"]))

cli.command(
    description = "Calculate the batch size for a reindex",
    flags = [cli.flag("shards", type="int", default=1)],
    run = main,
)
```

Inspect direct children of the designated directory after resolving the component source. This keeps helper modules in subdirectories private and ordinary project YAML out of the catalog. Discovery must use the effective component implementation for aliases and imports. List available names without executing command code, resolving secrets, or starting the component’s engine. YAML provides static descriptions. For Starlark, use the filename and any safely extractable literal metadata during listing. A computed description can be omitted. Help must never execute the handler or perform top-level script side effects.

## Execution contract

The host supplies the selected stack, component configuration, scoped environment, identity and prepared working directory through the existing custom-command mechanisms. Source paths for command definitions refer to the component package. Relative process paths used by steps resolve according to the existing step workdir rules, starting from the component workdir. Preserve cancellation, output masking and exit codes. Reuse existing execution ownership checks before running component-supplied code, including a preview.

A command can be an inspection, a calculation, or a mutation. A general custom command has no implicit plan operation. If a command has a declared preview through an action adapter, expose that capability through `actions plan`. Otherwise return a diagnostic without running the command. A name collision between YAML, Starlark and other action sources must report the competing files and names before dispatch. Running a command introduces no automatic apply hooks, state entries or component DAG edges.

## Extending the core action catalog

Core supplies the shared `actions list|plan|run` subtree for each registered component type. Type registration identifies the namespace and component resolver, so a custom type can use the same discovery and dispatch code as a built-in type. It resolves the component and stack, collects actions from built-in and enabled sources, checks name collisions, and displays help. Core also enforces execution ownership and prepares the workdir and identity when the operator requests a preview or run.

An action source contributes two things:

1. **Discovery metadata.** Given the component type and resolved instance, return each action's name, origin, description when available, and preview capability. Core can merge and display these entries without invoking an action.
2. **An invocation for the selected operation.** For a named entry and a requested preview or run, return a structured request that core can dispatch to an existing executor. Core preserves argument boundaries, cancellation, exit status and the executor's approval behavior.

The optional `cloudposse/hcl-actions` plugin is the first proposed external source. It reads Atmos HCL sidecars for any component type with a resolved implementation directory. Its Terraform-specific discovery also reads configured provider actions for Terraform components. For a provider action, it supplies the configured address and requested operation. Core routes that request through the selected component's Terraform plan or apply path. With the plugin absent, the same CLI and the built-in YAML and Starlark sources remain available. [HCL Actions PRD](hcl-actions.md)

## Acceptance criteria

1. A component with the two files above lists both commands. The YAML command reads the selected stack's index name. The standalone Starlark command accepts its typed flag and reads that same component context without a wrapper.
2. Two stacks with different component variables produce their respective results. Component aliases use their resolved implementation and preserve the selected instance identity.
3. Listing and help produce no command side effects, including for a Starlark file with top-level executable code. A duplicate name identifies both sources. A missing command lists valid choices.
4. With HCL Actions absent and no Terraform binary installed, a Helmfile instance and a registered custom component type can each list and run a YAML or Starlark command. A same-named Terraform instance in the same stack contributes no entries to either list. With the plugin enabled on a compatible Terraform component, a provider action appears alongside its built-in commands and retains its native preview and approval behavior.
5. A discovery-only component can list commands. Attempts to execute or preview fail before any step runs. Failures and cancellations propagate without an automatic retry.

The proposed directory and filename-based Starlark naming are review decisions. New component types participate through the same registration contract.

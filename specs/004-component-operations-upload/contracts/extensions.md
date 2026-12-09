# Contract: Execution Record Extensions

The envelope (`ExecUploadRequest`) does not change. These are the shapes of its `data` field.

## Component extension (all component types)

```json
{
  "version": 1,
  "components": [
    {
      "component": "vpc/subnets",
      "stack": "plat-use2-dev",
      "operation": "plan",
      "exit_code": 2,
      "state": "out_of_sync",
      "emulated": false,
      "has_changes": true,
      "has_errors": false,
      "resource_counts": { "create": 1, "change": 0, "replace": 0, "destroy": 0 }
    }
  ]
}
```

### Rules

- One entry for each component that ran, also for a single component.
- A component that a run skipped has no entry.
- `state` is absent when the command is not an operation.
- Terraform entries keep all current fields. Version stays 1.

### Per-type notes

| Type | `operation` source | `state` source |
|------|--------------------|----------------|
| Terraform | `plan`, `apply`/`deploy`, `destroy` | exit code: 0 `in_sync`, 2 `out_of_sync`, other `failed` |
| Helm | `diff` is `plan`, `apply`/`deploy`, `delete` is `destroy` | `changed` flag, error is `failed` |
| Helmfile | `diff` is `plan`, `apply`/`sync`, `destroy` | exit code (detailed), error is `failed` |
| Kubernetes | `diff`/`plan`, `apply`/`deploy`, `delete` | `changed` flag, error is `failed` |
| Ansible | check run is `plan`, playbook is `apply`, teardown playbook is `destroy` (emulated) | play recap |
| Packer | artifact lookup is `plan` (emulated), `build` is `apply`, artifact removal is `destroy` (emulated) | lookup result, exit code |
| Container | image lookup is `plan` (emulated), `build`+`push` is `apply`, tag removal is `destroy` (emulated) | lookup result, exit code |

## `describe affected` extension (version 2)

```json
{
  "version": 2,
  "head_sha": "9fceb02",
  "base_sha": "a1b2c3d",
  "stacks": [ { "stack": "plat-use2-dev", "component": "vpc", "deleted": false } ]
}
```

- `head_sha`: the pull request head on pull request events, the checked-out commit otherwise.
- `base_sha`: the base that `describe affected` compared. Empty when no base can be found.
- Version 1 consumers ignore the two new fields.

## Delivery

| Command | Delivery |
|---------|----------|
| every `plan`, `apply`, `destroy` of every type, Terraform `deploy`, `describe affected` | synchronous, up to the sync timeout |
| everything else | fire-and-forget |

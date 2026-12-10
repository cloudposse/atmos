# Data Model: Component Operations, Execution Upload and Pro Configuration

## Wire types (`pkg/pro/dtos`)

### State

`in_sync` | `out_of_sync` | `failed`.

### Operation

`plan` | `apply` | `destroy`.

### ComponentExecEntry

| Field | Type | Required | Notes |
|-------|------|----------|-------|
| `component` | string | yes | Full logical name, with slashes. |
| `stack` | string | yes | |
| `operation` | Operation | yes | |
| `exit_code` | int | yes | Raw. |
| `state` | State | when the type declares the operation | Absent for commands that are not operations. |
| `emulated` | bool | no | `true` for emulated operations. |
| `deleted` | bool | no | Present when `describe affected` marks the instance deleted. |
| `deletion_type` | string | no | `component` or `stack`. |
| `has_changes`, `has_errors`, `errors`, `warnings`, `resource_counts`, `changes`, `outputs`, `logs` | as today | no | Terraform fields stay. Other types add the fields their tool provides. |

### Extension

`{ "version": int, "components": [ComponentExecEntry, ...] }`. Each command has its own `version`. Terraform stays at 1. New component extensions start at 1.

### DescribeAffectedExtension (v2)

Adds `head_sha` and `base_sha` to the existing `{ version, stacks }`.

## Declaration types (`pkg/component`)

### OperationSpec

| Field | Notes |
|-------|-------|
| `Operation` | `plan`, `apply` or `destroy`. |
| `Commands` | The native commands that run it (for example `plan`; `apply` and `deploy`). |
| `Emulated` | `true` when the tool has no such command. |
| `Mapping` | `ExitCodeMapping`, or a function that reads a `Result`. |
| `Available` | `false` when the type cannot run it (for example Ansible `destroy` with no playbook). |

### Result

`ExitCode int`, `Changed *bool`, `Recap *AnsibleRecap`, `Err error`.

### ExitCodeMapping

An ordered map from exit code to State, with a `Default` State. A user mapping for a custom type has the same shape.

### OperationProvider (optional interface)

`Operations() []OperationSpec` and `Classify(op, Result) (State, bool)`. A type that does not implement it sends no state.

## Configuration types (`pkg/pro/config`)

### OperationConfig

`workflow string`, `inputs map[string]string` (templated), `command string` (custom types only), `exit_codes ExitCodeMapping` (custom types only).

### EventMap

`pull_request`, `merge_group`, `release`: activity to operation name or legacy object. `push`: operation name.

### Policy

| Field | Default |
|-------|---------|
| `plan_ttl` | none (no limit) |
| `destroy` | `false` |
| `drift_detection` | `false` |

## Rules and transitions

- After a successful `apply`, the state is `in_sync`.
- After a successful `destroy`, the state is `out_of_sync`, or `in_sync` when the instance is marked deleted.
- After any error, the state is `failed`.
- An unknown exit code uses the mapping `Default`. With no `Default`, the state is `failed`.
- An emulated lookup error gives `failed`.

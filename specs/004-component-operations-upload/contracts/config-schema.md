# Contract: Configuration

## `atmos.yaml`

```yaml
components:
  <type>:
    pro:
      operations:
        plan | apply | destroy:
          workflow: <file>          # dispatched workflow (built-in and custom types)
          inputs: { <name>: <template> }
          command: <existing command>   # custom types only
          exit_codes:                   # custom types only
            <code>: in_sync | out_of_sync | failed
            default: in_sync | out_of_sync | failed
```

## Stack manifest

```yaml
settings:
  pro:
    enabled: true
    pull_request:  { <activity>: plan | apply | destroy | none }   # a string is the new form
    merge_group:   { <activity>: plan | apply | destroy | none }
    release:       { <activity>: plan | apply | destroy | none }
    push: plan | apply | destroy | none
    policy:
      plan_ttl: <duration>      # default: no limit
      destroy: true | false     # default: false
      drift_detection: true | false  # default: false
```

A component can override one operation:

```yaml
components:
  terraform:
    <name>:
      settings:
        pro:
          operations:
            apply: { workflow: <file> }
```

## Validation rules

| Rule | Error names |
|------|-------------|
| More than one apply source in the merged stack | both keys |
| Unknown operation name | the key and the allowed names |
| Unknown event key or activity | the key |
| Invalid `plan_ttl` | the value |
| Unknown state in `exit_codes` | the key and the allowed states |
| Custom `command` not found on the type | the command and the type |
| A string and an object under one activity | not an error. The value type decides. |

Legacy object values (`{workflows: ...}`) are never validated by these rules.

## JSON Schema

Add the keys to `pkg/datafetcher/schema/atmos/config/1.0.json` and `pkg/datafetcher/schema/stacks/stack-config/1.0.json`. A golden test fails when the schemas and the types drift.

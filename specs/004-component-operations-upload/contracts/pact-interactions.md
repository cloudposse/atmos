# Contract: Pact Consumer Interactions

Style follows `specs/001-pact-consumer-contracts` and `specs/002-pro-exec-metadata`. Each new extension has three interactions. Field matchers use types, not values, for new fields.

| Extension | No changes | Changes | Failure |
|-----------|-----------|---------|---------|
| terraform `destroy` | exit 0, `state: in_sync` for a deleted instance | exit 0, `state: out_of_sync` | exit 1, `state: failed` |
| helm | `plan`, `in_sync` | `plan`, `out_of_sync` | `apply`, `failed` |
| helmfile | `plan`, `in_sync` | `plan`, `out_of_sync` | `apply`, `failed` |
| kubernetes | `plan`, `in_sync` | `plan`, `out_of_sync` | `apply`, `failed` |
| ansible | recap changed=0 | recap changed>0 | recap failed>0 |
| packer | emulated `plan` finds artifact | emulated `plan` finds none | emulated lookup error |
| container | emulated `plan` finds image | emulated `plan` finds none | emulated lookup error |
| describe affected v2 | `base_sha` present | `base_sha` empty | not applicable |

Each file stays under 600 lines. Each interaction asserts `execution_id`, `command`, `exit_code` and the extension body through type matchers.

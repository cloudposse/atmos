# Data Model: Component Output Contract

## OutputRef (input of the function)
| Field | Type | Rule |
|-------|------|------|
| component | string | Required. Unique across types in the stack (FR-016). |
| stack | string | Optional. Defaults to the stack of the reader (FR-003). |
| key | string | Required. |

## OutputValue
| Field | Type | Rule |
|-------|------|------|
| key | string | Unique in one OutputSet. |
| value | any | A string, number, bool, list or map. |
| sensitive | bool | True when the source marks it sensitive. Masked on upload and in logs. |
| kind | enum | `identifying` or `metadata` or `other` (FR-002b). |
| empty | bool | True for a metadata key that the real system does not carry. |

## OutputSet (result of one lookup)
| Field | Type | Rule |
|-------|------|------|
| component | string | |
| stack | string | |
| type | string | One of the seven registered component types. |
| values | map[string]OutputValue | Contains every mandatory key of the type (FR-002). |
| read_at | time | Time of the lookup. |

## OutputContract (per type, static)
| Field | Type | Rule |
|-------|------|------|
| type | string | |
| identifying | []string | A read fails if one is missing. |
| metadata | []string | May be empty. |

Values (FR-002): container identifying `image`, `digest`, metadata `built_at`, `commit`, `tags`. Packer identifying `artifact_id`, metadata `built_at`, `commit`, `tags`. Helm and Helmfile identifying `release`, `namespace`, `revision`. Kubernetes identifying `namespace` and the resource names. Terraform: the root module outputs. Ansible: none declared by Atmos.

## CacheEntry (one command, memory only)
| Field | Type | Rule |
|-------|------|------|
| key | (stack, component) | |
| result | OutputSet or error | A failure is stored (FR-008b). |
| state | enum | `loading`, `done`, `invalidated`. |

Transitions: `loading` to `done` when the lookup returns. `done` to `invalidated` when the component runs in the same command. An invalidated entry is looked up again by the next reader.

## RecordOutputs (Atmos Pro, extension `outputs` v1)
| Field | Type | Rule |
|-------|------|------|
| component, stack | string | |
| values | map | Masked before upload. |
| error | string | Set instead of `values` when the read failed (FR-010). |

## PackerArtifact (Packer reader, memory only)
| Field | Type | Rule |
|-------|------|------|
| artifact_id | string | From the build manifest of the last run. Required (FR-007e). |
| builder | string | From the manifest. Selects the verifier. An unknown builder fails the read. |
| verified | bool | True after the verifier confirmed the artifact in AWS or HCP Packer. A read never returns an unverified artifact. |

## HCPServicePrincipal (identity kind, `pkg/auth`)
| Field | Type | Rule |
|-------|------|------|
| client_id | string | From a secret source, never inline. |
| client_secret | string | Masked like every secret. |

The kind name is chosen in T065 (research R15).


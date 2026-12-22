# Guided migration implementation record

December 2026 · Development checkpoint · [Migration PRD](migration.md)

## Inputs and boundaries

The command, inventory, capability and HCP source extend this repository's Apache-2.0 code. The earlier local migration prototype supplied the assessment and navigation foundation. The prior design and site patch were local planning inputs. No upstream Terraform implementation, private state schema, translator output, vendor examples or upstream test suite is part of the migration implementation. The plugin uses the existing Atmos SDK and native command transport. No generated RPC bindings changed.

Public interface references include the [organization API](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/organizations), [workspaces](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces), [state versions](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/state-versions), [Stacks](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/stacks), [deployments](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/stacks/deployments), [Stack states](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/stacks/states), [CLI login](https://developer.hashicorp.com/terraform/cli/commands/login), [S3 backend](https://developer.hashicorp.com/terraform/language/backend/s3) and [engine import](https://developer.hashicorp.com/terraform/cli/commands/import).

The independent behavioral observation was limited to format 1 resource instance field names and the distinction between generation and current state. The implementation checks the exact completed current record. All test identifiers and relationships are synthetic. No tenant exports or signed URLs are distributed. Workspace bytes originate from the installed engine's documented state command during tests. The transfer path compares the public top-level serial and lineage only and validates supplied checksums. It does not decode resource internals or require a JSON view. See [state push safety checks](https://developer.hashicorp.com/terraform/cli/commands/state/push), [workspace locking](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/workspaces) and [workspace runs](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/run). Tests separately inspect documented engine output. Generated Atmos YAML and backend JSON reference the original reviewed configuration. They carry no source credentials, import IDs or state. Treat destination state and receipts as private.

## Dependency review

The integration uses existing module versions. The plugin module resolves Atmos and the SDK from the local checkout. The review enumerated dependencies with Go 1.27.1 using `go list -deps -test` on the command, migration, plugin bootstrap, backend, SDK plugin and HCP modules, including the migration integration build. Module versions and checksums are pinned by the root, SDK and [plugin module](../../plugins/hcp/go.mod) manifests and sum files. No Terraform executable, engine internals or provider binary is linked or bundled.

| Component | Version | License evidence |
| --- | --- | --- |
| Cobra and Huh | 1.10.2 and 1.0.0 | Apache-2.0 and MIT |
| HashiCorp go-plugin | 1.7.0 | MPL-2.0 |
| gRPC Go | 1.83.2 and 1.85.0 | Apache-2.0 |
| AWS SDK Go v2 S3 and STS | 1.110.0 and 1.48.0 | Apache-2.0 |
| Azure Identity and Blob SDKs | 1.14.0 and 1.7.0 | MIT |
| HashiCorp random provider | 3.7.2 | MPL-2.0 in the official archive and [release license](https://github.com/hashicorp/terraform-provider-random/blob/v3.7.2/LICENSE) |
| HashiCorp time provider | 0.13.1 | MPL-2.0 in the official archive and [release license](https://github.com/hashicorp/terraform-provider-time/blob/v0.13.1/LICENSE) |
| Terraform CLI | 1.15.6 | Independently installed BUSL executable, invoked only through public commands |
| OpenTofu CLI | 1.12.2 | Independently installed MPL-2.0 executable |

The Darwin arm64 random archive matched the [published checksums](https://releases.hashicorp.com/terraform-provider-random/3.7.2/terraform-provider-random_3.7.2_SHA256SUMS) with SHA-256 `1e86bcd7ebec85ba336b423ba1db046aeaa3c0e5f921039b3f1a6fc2f978feab`. The [time archive](https://releases.hashicorp.com/terraform-provider-time/0.13.1/terraform-provider-time_0.13.1_SHA256SUMS) matched `772ff8dbdbef968651ab3ae76d04afd355c32f8a868d03244db3f8496e462690`. Both providers are test inputs only. No provider source or binaries are included. Existing website packages and generated site outputs have no new dependency declarations.

The local evidence ledger covers 567 external Go module versions and records module paths, versions, license filenames, text classifications and SHA-256 hashes. This scan checks module-level files. It cannot establish every file's provenance, grant distribution rights or replace a license review. Stop any new route whose rights are unclear.

## Verification limits

Both engines read three fresh destinations with matching IDs and zero planned changes on local storage and isolated S3. The checks included selection boundaries, a lost write acknowledgment, idempotent retry, denied replacement and lock contention. Verification of an adopted selection does not establish platform independence. Live HCP, AWS and Azure permissions, service-side contention, external readers, production identity, policy and cutover remain open.

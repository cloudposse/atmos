# Migrating from HCP Terraform (Terraform Cloud)

Use this reference when a team wants to move hosted state and runs to Atmos.
See the [operator walkthrough](https://atmos.tools/migrate/hcp-terraform) for a worked example.

## Identify the source

Ask who runs plans and where the authoritative state lives. The word “workspace” alone is ambiguous.

| What the user has | Where to start |
| --- | --- |
| HCP Terraform or compatible Terraform Enterprise (TFE) workspace | Select the hosted workspace by organization and ID. Preserve its finalized snapshot. |
| HCP Stack deployment | Select both the parent Stack and deployment. Follow the import guidance below. |
| Terraform CLI workspaces in a shared backend | Read [from-terraform-workspaces.md](from-terraform-workspaces.md). Existing state can stay in place. |
| Only local Stack HCL files | See [Terraform Stacks HCL](https://atmos.tools/components/terraform/hcl-stacks). Reading configuration does not transfer hosted state. |

Use `atmos migrate` for hosted adoption. Reserve `atmos terraform migrate` for tfmigrate operations.

## Lead with the guided workflow

Check `atmos migrate --help` for `plan`, `rehearse`, `adopt` and `verify`. This development workflow
requires matching Atmos and native source plugin builds. If unavailable, explain the missing
prerequisite. Do not substitute a state download script or a manual state push.

Have the operator sign in privately and start in an empty directory outside the source checkout.
Skip login when already authenticated.

```shell
terraform login
atmos migrate
```

Use `atmos migrate --accessible` for plain text prompts. Let Atmos drive discovery, staging,
engine commands, provisioning and verification. Keep the interactive prompts with the operator.
Never ask them to send credentials or state in chat, prepare review JSON, copy approval hashes
or wrap the workflow in a shell script.

On first use, the operator supplies a reviewed package directory containing `plugin.yaml`,
the exact credential host and an independently verified SHA-256 of the platform executable.
Check the package identity and host before approving trust. Never derive trust from the candidate
binary alone. For TFE, sign in with `terraform login tfe.example.com` using the actual hostname.
Use the same host in the trust prompt. Enterprise state downloads must stay on that HTTPS origin.

## Rehearse one workspace

For example, take `payments-dev` from a team that runs Terraform in `infra/payments`.

1. Confirm the organization, project, workspace ID and applied revision. Review visibility gaps.
    An explicit empty state means there is nothing to copy. Missing permission proves nothing about state.
2. Select only `payments-dev`. Leave Stacks unselected. Start with local storage for private evaluation,
    or choose S3 and confirm the bucket, region, caller account and profile. S3 evaluation keys use
    `evaluation/`. An evaluation adoption still writes. Final S3 keys require retained source locks.
3. Choose the installed engine that matches the source. For OpenTofu, select `tofu` and prove compatibility
    in rehearsal. Point Atmos at the applied revision's `infra/payments` directory and name the component
    `payments`. Review the staged file list and backend adjustments. Keep the original checkout intact.
4. Compare the exact state version, destination key, proposed stack, generated backend and locking settings.
    Atmos copies the complete workspace snapshot without rewriting resource data. Stop on checksum mismatch,
    unverifiable identity, source changes or destination collisions.
5. Get consent before running the reviewed configuration and providers. Rehearsal uses temporary storage
    and leaves the source unlocked. Require a zero-change plan. For an assessment-only request, stop here
    or earlier. Never treat a request to assess as approval to copy.

The guided copy stages Terraform source and the provider lock file. It removes root backend and cloud
blocks from native HCL copies. It excludes variable files and other assets. Check for embedded secrets,
external modules, symlinks, unsupported JSON backends, unavailable inputs and missing provider credentials.
If the original behavior cannot be reproduced, explain the gap and stop.

## Handle HCP Stack deployments separately

A description is incomplete evidence for a state transfer. Confirm the exact completed current description
ID. Generation alone can match multiple records. Choose a separate original root and unique component name
for each component instance. Preserve module paths and index keys. Ask the operator to enter an independently
verified, provider-documented import ID for each address at the prompt. Never guess from `values.id`,
construct state or use secret identifiers as engine arguments. IDs must be reentered on resume.

Use local or evaluation storage. Atmos drives native imports and checks the resulting plan.
A successful import cannot prove that private provider data survived. Final S3 copy is workspace-only.

## Approve, verify and recover

- **Before adoption**, freeze writers and resolve active or queued runs. Explain that Atmos may provision
  missing storage before locking the source. Final S3 transfer requires separate, explicit consent to retain
  source locks and to write. Never approve either on the user's behalf.
- **After adoption**, require a fresh destination readback and a zero-change engine plan for each mapped
  configuration. For the single workspace above, expect one of each. A state readback alone proves no
  configuration equivalence. Atmos does not run an infrastructure apply.
- **After cancellation or interruption**, preserve the checkout, destination and private records under
  `.atmos/migrations`. Run `atmos migrate` again in the same project. Resume rechecks trust and inputs
  without carrying forward approval. A completed session offers verification only. Reconcile changed
  inputs after a partial write before proceeding. Never delete destination state to make a retry pass.
- **Before handoff**, compare retained lock owner and reason with the protected record. Atmos leaves locks
  in place even on failure. Coordinate manual recovery with the administrator. Never force a foreign lock.
  Account for variables, secrets, policies, VCS triggers, remote-state readers, CI identity and rollback.
  Keep a single writer and report the remaining dependencies explicitly.

If the user specifically needs unattended batches, consult `atmos migrate plan --help` for filtering,
history and backend options. Treat a failed-only retry as a fresh review and track pending units separately.

# Migrate existing deployments into Atmos

**Status** — Development checkpoint, December 2026. See the [operator guide](../../website/docs/migration/hcp-terraform.mdx) and [provenance record](migration-provenance.md). The broader workflow below remains proposed.

## Source and adoption boundaries

`atmos migrate` selects a trusted source, saves its inventory and routes supported operations to a host adapter. A source can provide discovery alone. For example, a stateless site inventory needs no engine, state store or login. An unknown adapter cannot authorize adoption.

The HCP plugin declares `adapter: terraform` in its discovery capability. The host registers the Terraform and OpenTofu workflow separately. That adapter owns the login file, workspace and Stack selection, evidence format, configuration staging, backend settings, engine calls and verification. The generic inventory records the adapter name with the source identity. Older assessments without that binding remain readable. Discover again before adoption.

## Guided Terraform migration

The interactive entry point is `atmos migrate` after login from a private directory. A trusted source package and independently verified executable digest are prerequisites until a signed distribution exists. The first run can create a host-bound user pin after explicit consent. It does not replace existing policy or run an unverified source. The same inventory, per-unit selection, destination detection, plan, provider-independent transfer and engine checks serve the automation commands.

The operator selects original roots and supplies explicit nonsecret import identities when required. Stage only Terraform configuration and provider lock files. Remove native HCL root backend and cloud blocks from copies, display the adjustments and reject unsupported configurations. Preserve originals. Rehearsal uses disposable local storage. Require fresh informed approval for provisioning and adoption and separate opt-in to retained final-copy locks. Reopen storage, verify the received bytes and run a fresh engine plan against the reviewed configuration. Writer handoff stays manual.

Save private choices and observed digests under `.atmos/migrations/guided`. Persist no credentials, import IDs, source bodies or grants of approval in the checkpoint. Resume by rerunning the same command. Revalidate the user pin, scope, version, roots and destination. Rehearse and approve again before any resumed transfer. A completed session permits readback only. Changes after copying starts require manual reconciliation. Unattended batch options remain in the individual commands.

## Implemented scope

- `sources`, `discover` and `list` use the migration capability. Discovery without an organization lists visible organizations. A scoped assessment includes projects, ordinary workspaces, Stacks, deployments and state metadata. It preserves permission and pagination gaps. Visibility, input precedence and readers remain unverified.
- `plan` searches or filters three groups independently. Stack IDs constrain deployment IDs. A Stack alone never grants transfer authority. A project name selects a local assessment, independently of a hosted project. Review the rendered files, distinct keys and digest. The standard layout supports literal component backend settings or a new scaffold.
- `adopt` and `verify` rebuild the selection and require an exact approval digest. The optional source runs only with a user-pinned executable. The login host must match its declared credential host. The migration host passes the scoped grant over the existing plugin RPC. Enterprise host selection must match the user pin and login entry. The engine runs separately with an isolated home. Use a trusted machine and private storage.
- A workspace requires a finalized version and a compatible opaque snapshot. Verify exact destination bytes independently of configuration availability. Only a zero-change plan with reviewed original configuration counts as behavior evidence. A deployment requires one completed current state ID. Generation is insufficient. Re-list before and after reading evidence. Reject unsupported mappings. The public Stack API documents a description download. The documented translation command targets Stacks and provides no reverse snapshot route. Use original component roots and reviewed address-to-import mappings, including nested modules and index keys. The provider owns import semantics. No resource catalog, attribute inference or generated resource configuration is needed.
- The project lock serializes local adoption. Each new object requires conditional creation. A private intent digest permits a retry after a lost acknowledgment. Verification rereads the destination, checks byte identity and requires a zero-change isolated plan for configured targets. An interruption can leave reviewed files and a subset of destinations. Resume with the same assessment and digest. No infrastructure apply or ownership handoff occurs. Only an explicitly approved final S3 workspace copy can acquire a source lock, which remains held for the operator.
- Local and S3 evaluation passed with both engines listed in the provenance record. S3 uses a lockfile. Azure configuration and create-only storage use the standard blob backend, with live provisioning and lease behavior still unverified. Do not use this checkpoint for production cutover. Keep registration separate until [#3783](https://github.com/cloudposse/atmos/pull/3783) establishes a shared contract.

### Workspace copy controls

The workspace benchmark includes a saved-metadata dry run, explicit ID, tag and glob filtering, separate no-state outcomes, bounded parallel source reads and serialized conditional writes. Show actual keys, backend keys and Terraform workspace prefixes before approval. Detect collisions across active and archival state, lockfiles and metadata. Preserve history separately. Verify source checksums and compare top-level serial and lineage with the service record. Neither an independently computed digest nor a matching serial alone establishes payload identity. Keep all resource internals opaque.

Rehearsal uses private engine directories only. The separate final-copy plan binds destination account, profile, region, encryption, history and exact source versions. Before final transfer, reject active or queued runs and unknown ownership. Require explicit lock consent and a matching owner and unique reason. Preserve the lock record for manual recovery on failure or success. A retry narrows the previous scope and requires fresh approval. Never provide a force-unlock path.

**Proposed decision.** Put the migration workflow in Atmos core under `atmos migrate`. Let installed plugins and built-in providers supply source integrations through the existing capability registry. Start with HCP Terraform workspaces and HCP Terraform Stacks. Release each path when it passes its own acceptance tests.

**Success means a team can leave.** From a clean checkout, a teammate can run the migrated deployment with the intended inputs, dependencies and state after removing the migration plugin and revoking access to the old platform. If a source dependency remains, Atmos must name it and explain what still needs to move.

## The problem

A platform team wants to move a development service out of HCP before moving production. It has one workspace for networking and a Stack deployment with two application components. The applications read network outputs. A shared variable set supplies credentials. A production workspace still reads one network output.

A configuration converter can produce three plausible manifests while missing a state boundary, a secret or a downstream reader. A green plan against the wrong account is just as dangerous. The operator needs to see what will move, what will keep working, and which system can still change each resource.

The first useful result is a **read-only assessment**. An operator can use it to estimate a migration without committing to a backend, changing a repository or granting write access.

## Three different user intentions

| Intent | Command or integration | What remains afterwards |
|---|---|---|
| Run existing configuration in place | Component discovery, such as the Stack Adapter or Terragrunt plugin | The source format and its runtime integration remain active. |
| Register an existing deployment | `atmos stack add` as proposed in [#3783](https://github.com/cloudposse/atmos/pull/3783) | Atmos records how to use the existing deployment. Ownership need not change. |
| Leave a management platform or remove a wrapper | Proposed `atmos migrate` | The selected destination can operate independently after verified cutover. |

Keep `atmos stack convert` for manifest format changes and [`atmos terraform migrate`](../../cmd/terraform/migrate/migrate.go) for tfmigrate operations on existing Terraform components. A migration may produce several stacks, shared settings and changes to state ownership before any Atmos stack exists. That is why this draft recommends a top-level command.

The [Terragrunt proposal](terragrunt-support.md) mentions `atmos migrate terragrunt` for setup. Keep that use case with registration when it retains Terragrunt. Reserve source names for arguments to `discover`. The [XDG proposal](xdg-base-directory-specification.md) concerns local file relocation. Reconcile both proposals before reserving command names. Preserve any shipped command behavior.

## First operator journey

The following commands illustrate proposed behavior. The operator has selected a trusted HCP plugin and configured read-only authentication through Atmos. The example names a local migration project with `--project`. The HCP organization is a separate source selector.

```shell
atmos migrate sources
atmos migrate discover hcp --organization acme --project exit-demo
atmos migrate list --project exit-demo
atmos migrate stage --project exit-demo --select deployment:payments/dev
atmos migrate audit --project exit-demo
atmos migrate plan --project exit-demo --out dev.plan
atmos migrate apply --project exit-demo --plan dev.plan
atmos migrate verify --project exit-demo
atmos migrate status --project exit-demo
```

An illustrative staging result follows.

```text
Selected    payments/dev       2 component instances
Requires    network-dev        supplies vpc_id to api
Consumer    reporting/prod     still reads network-dev outputs
Blocked     api                missing secret reference for DB_PASSWORD
Blocked     network-dev        reporting/prod has no replacement output path
Unchanged   production         outside the selected batch
```

Staging explains dependencies and proposes additions. It never silently expands the approved write scope. The operator can include the network workspace, supply a compatible external output, or defer the selection. A retained HCP dependency prevents a full exit claim. Production stays untouched. When an operator lacks permission to enumerate readers, report unknown coverage and require explicit external evidence before cutover.

| Step | Required behavior |
|---|---|
| Sources and discovery | List installed capabilities and versions without loading arbitrary executables. Query only the selected source and scope. Record pagination, permissions and incomplete results. Discovery may write a protected local inventory. It cannot run user hooks, initialize providers or modify the source. |
| List, stage and unstage | Select stable IDs or unambiguous names. Show direct and transitive dependencies, downstream readers, destination collisions and reasons for inclusion. Leave unrelated units alone. |
| Audit | Recompute findings over the requested batch. Include a stable code, affected ID, evidence, impact and remedy. Report blockers separately from warnings. Unknown ownership, lost identities and unhandled required behavior block cutover. |
| Plan | Render proposed files and state operations in isolation. Show the diff, source versions, destination identities, required access and recovery steps. Explicitly distinguish static checks from provider-backed verification that may need credentials or network access. |
| Apply | Accept only a reviewed plan with matching inputs. Confirm the exact write set. Write approved configuration and transfer state only where explicitly selected. Never run an infrastructure apply as part of migration. |
| Verify and status | Report coverage, identity, plan results, remaining dependencies and the active writer for each unit. Expose the next safe step after a failure. Repeating a completed operation must produce no additional writes. |

Every inspection command supports structured JSON with a versioned schema and redacted diagnostics. Interactive and automated callers use the same checks. An agent can prepare a plan. Approval must be bound to the reviewed plan and the caller's existing authorization.

## Architecture and ownership

### Extend the existing registry

Use the [component plugin contracts](../../proto/atmos/plugin/v1/plugin.proto) and their manifest validation, version negotiation, pinning and collision checks. Existing `component.discovery` provides instances and edges. `component.preparation` prepares an operation. `component.state` resolves a backend and workspace. None of these alone grants authority to export or overwrite state.

The [adoption interface in #3783](https://github.com/cloudposse/atmos/pull/3783) detects local paths and registers a selection under a project lock. Preserve that API for existing callers. Remote enumeration must happen outside the manifest lock. Adapt reviewed local writes to the shared registration writer where supported. A batch needs a journal across files and backends even when each file write is atomic.

| Owner | Responsibility |
|---|---|
| Atmos core | Select sources, store inventory, resolve dependencies, stage batches, evaluate policy, present diffs, collect approval, coordinate locks, record progress and verify completion. |
| HCP plugin | Discover organizations, projects, workspaces, Stack deployments and associated configuration. Report export capabilities and versioned source identities. Keep HCP API details here. |
| Stack Adapter | Resolve local deployment and component HCL, inputs, sources and edges. Support HCL without requiring HCP access. |
| Terragrunt and other configuration plugins | Reuse discovery. Optionally propose native equivalents for supported behavior. Report anything that still requires the original wrapper. |
| Destination writers | Produce supported Atmos manifests and preserve unrelated user edits. Run the normal Atmos loader on generated files before publication. |
| Component-specific executors | Interpret engine state and provider identities, validate backend bindings, perform explicitly approved transfers and supply verification evidence. Stateful and stateless units share the workflow. |

Core calls plugins independently and joins results by stable identity. No plugin needs to launch another plugin. A customer with ordinary workspaces should not need the Stack Adapter. A customer with local HCL should not need the HCP plugin.

### Proposed optional contracts

Names below are design proposals. Negotiate each capability independently. An older plugin must continue to support existing operations without advertising migration.

| Capability | Input | Result |
|---|---|---|
| `migration.discovery` | Source scope, read grant and continuation cursor | Versioned inventory pages, dependencies, provenance and gaps |
| `migration.transform` | Selected units and explicit mappings | Declarative destination proposals, behavior differences and findings |
| `migration.export` | Exact source ID and immutable revision, authorized local output handle | Protected artifact reference, format, checksum and coverage |
| `migration.verify` | Expected identities and observed target evidence | Component-specific checks and discrepancies for core to evaluate |

Start with discovery and a built-in destination writer. Add each external capability only with a working host implementation, SDK, manifest validator and conformance tests. Reuse existing component services wherever their semantics suffice. A plain source can implement discovery alone. A plugin that returns an unknown state format can still provide an assessment.

Native plugins execute with process privileges. Capability negotiation is not a sandbox. Require trusted, pinned binaries, minimal process environments, scoped credentials and separate read and write authorization. Keep source credentials out of destination subprocesses. Never accept arbitrary commands or unrestricted file paths from a migration proposal.

## Inventory and durable decisions

Use a **source unit** for something selected in its original system and a **destination instance** for something Atmos will operate. A source unit may map to several instances. State ownership can span several instances and must be modeled separately.

| Record | Minimum data |
|---|---|
| Source | Provider, endpoint, tenant, stable external ID, revision and discovery coverage |
| Unit | Kind, parent, name, configuration location and revision, input references, provenance and namespaced provider details |
| Edge | Producer, consumer, reason, output or ordering requirement, external consumers and resolution status |
| Mapping | Source IDs, destination stack and component coordinates, engine choice where relevant, state strategy and operator-approved overrides |
| Ownership | Source and target identities, affected object set, responsible writer, transfer status and evidence |
| Plan and journal | Schema version, digest of all reviewed inputs, steps, preconditions, completed operations, recovery evidence and verification results |

Terraform lineage, serial, provider aliases and resource addresses belong in typed Terraform-specific data. Other providers must not invent Terraform fields. Keep the initial representation small. Require a stateless test provider that can discover, map and verify a unit without a workspace, backend or Terraform binary.

Keep three layers separate. The discovery snapshot records observed facts. A reviewable mapping file records durable user choices and secret references. A protected local journal records what actually happened. Rediscovery must preserve mappings, mark stale decisions and invalidate affected plans. Never silently remap an object by display name after deletion and recreation.

Use the existing Atmos project storage conventions for private data. Encrypt sensitive artifacts at rest. Keep decryption material outside the inventory. Only secret-free mappings and generated configuration belong in Git. Exclude state, plan files, cached exports, credentials and detailed logs. Provide explicit cleanup after recovery is no longer required.

## HCP requirements

### Ordinary workspaces

1. Inventory the repository, pinned revision, working directory, engine version, execution mode, tags, variable sets and precedence, environment, run triggers, state readers, policy requirements and latest state version. Flag unavailable inputs, private modules, agent-specific dependencies and platform-only behavior.
2. Default to one workspace per destination instance. Preserve module addresses and provider bindings. Show any proposed rename or split before writing. An empty workspace and an inaccessible state must produce different results.
3. Offer configuration-only adoption, retention of an existing supported backend, or verified snapshot transfer. Use the [workspace state versions API](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/state-versions) for authorized downloads. Never log signed download URLs.
4. Keep the current engine and provider versions for the baseline where available. Offer OpenTofu as a separately reviewed change. Report version, provider source and lock-file differences so operators can distinguish migration problems from engine changes.

### HCP Terraform Stacks

Discover deployments and state generations independently of ordinary workspaces. Join each deployment to its pinned HCL revision. Expand component instances with their actual keys. Preserve input bindings, provider aliases, output relationships, ordering and nested module addresses. Reconcile the configured inventory with state, including objects no longer in configuration. Report ambiguous matches individually.

For example, a deployment containing `component.network` and `component.api` can map to `dev/network` and `dev/api`. An indexed object inside the network component keeps its instance key. The component boundary becomes part of the destination state identity. If two targets would write the same backend key and workspace, stop before transfer.

| Available evidence | Permitted action |
|---|---|
| Verified complete raw export in a supported version | Preserve each compatible snapshot opaquely and check it through documented engine commands. Never reconstruct private state records. |
| State description with independently verified import identities | Submit explicit reviewed identifiers to the engine for import into isolated empty state. Show unavailable attributes and prove the resulting identity and behavior. Some providers require compound import IDs. |
| Missing identities, unsupported records, unknown export version or incomplete access | Produce inventory and a remediation report. Block the affected ownership transfer. Never infer an empty target or discard unknown records. |

The [HCP Stack States API](https://developer.hashicorp.com/terraform/cloud-docs/api-docs/stacks/states) documents a description download. A local [Terraform translation](https://developer.hashicorp.com/terraform/cli/commands/stacks/migrate/translate-state) produces a binary artifact. Treat these as different inputs until a live fixture establishes equivalence. No production promise depends on a private binary format remaining stable.

A team may keep its local HCL and the Stack Adapter while leaving HCP. Call that **HCP exit with HCL retained**. For a **native Atmos conversion**, require a second clean-checkout test with the Stack Adapter removed. Both modes must work without the HCP plugin or HCP credentials. Start native generation with YAML. Other output formats need separate parity tests.

### Terragrunt as a second source

Use a single unit with an include, shared inputs and a dependency output as the first conversion fixture. Compare the resolved module revision, effective inputs, generated provider and backend behavior, working directory and state identity. An arbitrary hook or runtime expression with no verified equivalent must identify the owning file and block native conversion. Offer continued Terragrunt-backed registration as a separate choice. Never silently drop behavior or run hooks during discovery.

## State transfer and recovery

A batch can involve multiple independent systems. Each transfer has its own durable progress record. Do not promise atomic commits across backends.

1. **Establish a baseline.** Capture account, region, provider aliases, source revision, object identities, outputs, state revision and existing drift. Bind the target to a specific backend, key and workspace. Require an empty target for the initial release. Reusing an already owned backend is a distinct, explicit mode.
2. **Rehearse.** Work against protected, isolated copies. Compare resources and outputs with the source. Report missing, duplicated and unexpected objects, including objects outside the selected configuration. Require zero unexpected creates, updates, destroys or replacements. In the first release, unresolved drift blocks automated cutover.
3. **Approve.** Bind the review to the batch, mappings, plugin versions, configuration hashes, source state revisions and target preconditions. A changed input invalidates approval. Check external readers and run triggers again.
4. **Quiesce.** Obtain evidence that the old writer is paused and no run is in flight. Acquire supported locks in a stable order. Re-read both ends, save a restorable encrypted snapshot and record the operator's recovery path. If exclusivity cannot be established, stop at rehearsal.
5. **Transfer.** Keep destination automation disabled. Record intent before each write. Use a conditional write or a held lock. Read back the result, verify its identity and checksum, then record completion. Never force an overwrite, delete source state or automatically destroy the old workspace.
6. **Verify and hand off.** Run a normal refresh-enabled plan against the intended target using destination credentials. Compare identities, effective outputs, dependent reads and policy coverage. Require explicit handoff before enabling the new writer. Confirm the old writer stays disabled. Record who owns each transferred object.
7. **Recover.** On interruption, inspect actual remote versions before retrying. A matching completed write resumes at verification. An unexpected version stops the batch. Before any destination changes, an operator may restore the old writer after confirming the target is disabled and state is consistent. After destination changes, require reconciliation against current state. Never restore a stale snapshot automatically.

A failed batch must show which units moved, which remain on the source and which have an uncertain writer. Unknown ownership blocks both further writes and a successful exit report. Successful units remain protected when another batch runs.

## Security and compatibility

- Discovery uses least-privilege read access. Never temporarily reconfigure a source workspace to reveal sensitive variables. Request a replacement secret reference and test its availability without printing the value.
- Treat source text and plugin results as untrusted input. Validate paths and schemas, reject traversal and duplicate coordinates, and keep downloaded modules, provider execution and hooks out of passive discovery.
- Treat plans and state as sensitive. Redact logs and JSON, restrict local file permissions, isolate credentials and test with sentinel secrets. An expired grant must stop the operation before the next write.
- Keep registration usable without a migration store or an installed migration plugin. Do not change discovery defaults, install plugins implicitly or alter existing projects on upgrade.
- Defer arbitrary policy translation, source decommissioning, ongoing bidirectional synchronization, automatic state merges into nonempty targets and support claims for untested platforms.

## Website requirement — a permanent /migrate section

Ship a [Migrate to Atmos landing page](../../website/docs/migration/index.mdx) at `/migrate` independently of the migration CLI. Readers choose a guide by their current tool and intended outcome. Make the Migration Guides heading in Learn open the page and retain the individual guides beneath it. Give the section a direct link from the site's primary navigation. Keep the section useful for manual migrations and users who want to keep their existing tool.

**Existing content.** Index all nine guides under `website/docs/migration`. Group native Terraform, CLI workspaces, Terragrunt, Terramate and Fogg together. Give Rain a CloudFormation entry and group Makefiles, Justfiles and Taskfile under automation. Link the existing Leapp, legacy Actions and component rename guides in place. Keep existing canonical URLs, anchors and the Rain redirect. Do not copy guide bodies. Use `/migrate/<source>` for new guides. Moving old pages later requires redirects and a link audit.

| Guide to publish | Release condition and reader outcome |
|---|---|
| `/migrate/hcp-terraform` | Read-only discovery is available. Choose between workspaces and Stacks, understand required permissions and assess missing access without granting write permissions. |
| `/migrate/hcp-terraform/workspaces` | The workspace transfer gate passes. Follow a real development workspace through variable mapping, state transfer, consumer checks and recovery. Distinguish hosted workspaces from Terraform CLI workspaces. |
| `/migrate/hcp-terraform/stacks` | The deployment gate passes. Choose retained HCL or native conversion, identify supported export paths and verify each destination owner. Include a blocked example when descriptions lack import identities. |
| Existing Terragrunt guide | Extend in place when native conversion ships. Compare continued plugin use with removing the wrapper. Show an unsupported hook and how to stop safely. |
| Each subsequent integration | Publish the guide and landing-page entry in the same release as its user-facing capability. Reuse an existing guide if it already owns that journey. |

**Definition of done.** Each new path must state the minimum Atmos and plugin versions, required access, what changes, what stays and which dependencies can be removed. Walk through one runnable example from baseline to verification with expected output, a failure case, recovery and cleanup. Label assessment-only support explicitly. Link to the component integration and command reference. Never send readers to unreleased commands or empty pages. Test the documented example on a clean checkout and validate the generated site, navigation, search, mobile layout, legacy paths and all outbound guide links. Add a coverage test so a new guide cannot silently disappear from the index. Treat a guide as a release requirement even when the feature ships as a plugin.

## Release gates

Each milestone is independently releasable. Assessments must clearly distinguish inventory coverage from cutover support.

| Milestone | Evidence required |
|---|---|
| 1. Read-only assessment | Exercise both HCP source types in a disposable tenant. Verify pagination, access gaps, denied writes, shared variable precedence, external readers, redaction and repeatable discovery. Demonstrate a stateless provider with no Terraform dependency. |
| 2. Workspace migration | Migrate a real test workspace to an isolated supported backend. Demonstrate unchanged identities, output consumers, Terraform and OpenTofu plans in separate trials, stale-plan rejection, safe restart and a clean checkout without HCP access. |
| 3. Stack migration | Capture a real deployment export and document exactly what it contains. Test multiple components, keyed instances, a cross-component output, provider-specific state and partial access. Release only the independently verified export or import routes. |
| 4. Second source | Convert the bounded Terragrunt fixture using the same workflow. Remove Terragrunt and its plugin, prove equivalent behavior and show a blocked unsupported hook. Keep registration tests green. |

### Mandatory acceptance tests

- **Coverage.** Every source object maps to exactly one active destination owner or has a recorded exclusion with its continuing owner. An unexplained count difference, duplicate identity or changed output fails verification.
- **Controls.** Empty state must show creates. A replacement-producing configuration must fail the gate. Test a wrong account, a changed source serial, an occupied target, a missing provider, an unsupported export and a hidden downstream reader.
- **Recovery.** Interrupt before the first write, between two targets, after a remote write but before local confirmation, and before writer handoff. Rerun each case. No duplicate write and no concurrent writers are permitted.
- **Repeatability.** Rediscover after a partial migration. Preserve operator mappings, completed batches and unrelated files. A second successful run produces an empty diff. A clean checkout requires no private migration journal.
- **Independence.** Revoke source credentials and remove migration-only plugins. From a second machine, discover the migrated instances, verify dependencies and reproduce the expected plan using destination access alone.

## Evidence and open decisions

A previous experiment explored provider imports. Its translator artifacts are outside this implementation. The current gate relies on public interfaces and independently generated inputs. Keep a deployment description separate from a workspace snapshot.

Before extending the supported matrix, validate hosted API permissions, download origins, redirects, real deployment status transitions and provider-specific identity rules. Verify locking across machines, backend policies, credential isolation, recovery with competing writers and independent operation without the original platform. Source pause, reader migration and writer handoff need separate review. Unsupported routes remain assessment-only.

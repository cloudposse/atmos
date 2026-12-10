# Research: Component Output Contract

Each item gives the decision, the reason, and the alternatives. Items marked **To verify** need a check in code during the first PR that touches them. The plan does not depend on their outcome, only on the stated fallback.

## R1. Where the generic function is dispatched
- **Decision**: Add one tag constant (`!stack.output`) in `pkg/utils/yaml_utils.go` and one dispatch case in `internal/exec/yaml_func_utils.go`, next to `!terraform.state`. The handler goes in `internal/exec/yaml_func_output.go`.
- **Rationale**: `!terraform.state` is dispatched there today (`matchesPrefix(input, u.AtmosYamlFuncTerraformState, skip)`). The `skip` list already supports describe-style skipping.
- **Alternatives**: A new top-level package for the tag (rejected: the dispatch is in `internal/exec`).

## R2. Final function name
- **Decision**: `!stack.output <component> [<stack>] <key>`. Final, in the namespace of `atmos stack`.
- **Rationale**: Short, generic, matches `!terraform.output` by analogy. No per-type name (spec FR-003).
- **Verified**: no clash with an existing tag. `!output` never shipped, so there is no alias.
- **Alternatives**: `!component.output`, `!result`.

## R3. Reader interface and registry
- **Decision**: `OutputReader` interface in `pkg/component/output`. One implementation for each type, registered in `init()` of the type package. Lookup by component type string.
- **Rationale**: Constitution I and II. The component registry (`pkg/component/registry.go`) and the store registry are the models.
- **Alternatives**: A method on `ComponentProvider` (rejected: it widens an interface that all providers implement, including test mocks, and changes a stable contract); a `switch` on type (rejected by Constitution I).

## R4. Describe behavior and skip
- **Decision**: No flag of its own. `!stack.output` follows `--process-functions` (default true) and `--skip`, which reach `processNodesWithContext` as `skip []string`. Describe commands read live by default. (Decided by the user; replaces `--resolve-outputs`.)
- **Alternatives**: `--resolve-outputs` with `ATMOS_RESOLVE_OUTPUTS` (rejected: a flag for one function), `--enabled-functions` (rejected: does not exist).

## R5. `kind: container` and other kinds as dependency targets
- **Verified (T001)**: `schema.ComponentDependency.Kind` is documented as "terraform, helmfile, packer, plugin type". In `pkg/component/graph.go` (`addComponentDependencies`), a dependency whose non-empty `kind` differs from the declaring component's type is skipped with `continue`, so a modern `dependencies.components` entry with a different kind creates no graph edge. Legacy `settings.depends_on` entries have no kind and are not skipped. The describe-dependents index (`internal/exec/describe_dependents_index.go`) indexes components of every type, so `describe affected` is not blocked by this filter.
- **Verified by test (T005)**: `describe dependents` (used by `describe affected --include-dependents`) takes the target type from `kind` and defaults to the declaring component's type (`describe_dependents_lookup.go`, `dependencyTargetUnavailable`). A `kind: container` dependency from terraform, helmfile and packer links to a container component. Legacy `settings.depends_on` has no kind, and a modern entry without a kind targets the declaring type, so neither crosses types. `kind: container` therefore already works for `describe affected`; no code change is needed for it. The run-order graph in `pkg/component/graph.go` still skips cross-kind entries, which matches FR-009 (ordering is a workflow concern).
- **Decision (fallback)**: If container, helm, kubernetes or ansible are not accepted, the first PR that needs them extends the accepted set to all seven registered types. The check uses the component registry, not a fixed list.
- **Rationale**: FR-009 requires all seven as targets.

## R6. Live lookup per type
| Type | Source | Reuse |
|------|--------|-------|
| Terraform | state, as `!terraform.state` | the existing function code |
| Container | registry manifest and labels | the registry client from spec 004 (emulated plan) |
| Packer | AWS `DescribeImages` by AMI ID, or HCP Packer (R13) | `aws-sdk-go-v2/service/ec2`, a small HCP HTTP client |
| Helm, Helmfile | the release in the cluster | the Helm/kube client used by `pkg/component/helm` |
| Kubernetes | the resources in the cluster | the client in `pkg/component/kubernetes` |
| Ansible | the user-declared command | the Atmos shell |
- **Decision**: Reuse clients from the type packages. Wrap each as an injected `Lookup` interface so tests use mocks.
- **To verify**: What the Container reader can read for `built_at`, `commit` and `tags` (OCI labels such as `org.opencontainers.image.created` and `...revision`).

## R7. Per-command cache and concurrency
- **Decision**: A struct created for one command. It holds a map keyed by `(stack, component)` with a `sync.Mutex` and a single-flight entry. A failure is stored. `Invalidate` is called after a run of that component in the same command.
- **Rationale**: FR-008b, SC-010. Standard library only. No new dependency.
- **To verify**: Where the command-scoped object is created so that all readers of one command share it (likely next to the resolution context in `yaml_func_resolution_context.go`).

## R8. Record part and masking
- **Decision**: A new `outputs` extension key, version 1, built with `proexec.VersionedData`. The existing masking pass runs over the values before upload. Sensitive Terraform outputs stay masked.
- **To verify**: How masking is applied to the `data` extension today, and the size limit and the out-of-band path from spec 004.
- **Alternatives**: Put outputs in the envelope (rejected: breaks the additive rule of spec 004 FR-012).

## R9. Unique-name rule and editions
- **Decision**: A check in the stack processing step that fails when two types define the same component name in one stack. It runs for every stack and every project, with no edition gate and no journal entry. It ships in the one `major` PR with a migration note.
- **Verified (T003)**: 634 stack manifests under `tests/fixtures` and `examples` were scanned. No manifest defines the same component name under two types in one file (0 hits). Imports can still combine files, so the count is a lower bound.
- **Alternatives**: Check only stacks that use the function (rejected by the user); an edition-pin gate (rejected by the user: strict for everyone).

## R10. Ansible declared command
- **Decision**: A new key on the Ansible component, `output.command`, in the component config and in the schemas under `pkg/datafetcher/schema/`. Atmos runs it through the shell runner already used by custom commands, with the 30-second limit. It writes a JSON object to standard output.
- **To verify**: The shell runner API and how the component environment and identity are passed.

## R12. First test (PR 1)
- **Decision**: A new scenario `tests/fixtures/scenarios/describe-affected-mixed-types/` with a container, a Terraform, a Helmfile and a Packer component linked by `settings.depends_on`. A Go test runs `describe affected` on a changed file of the container component and asserts that all readers are listed.
- **To verify**: The existing scenario `dependencies-components-inheritance` already mixes types. Reuse its layout. Whether `settings.depends_on` accepts `kind` for container (see R5).

## R13. Packer cloud lookup
- **Decision**: The reader takes the artifact ID and the builder from the build manifest of the last run and confirms the artifact through an `ArtifactVerifier` registered by builder type. v1 has two verifiers: AWS (`amazon-*` builders, EC2 `DescribeImages` by AMI ID through the AWS SDK) and HCP Packer (HTTP API). Any other builder fails and names the builder.
- **Rationale**: The repo prefers SDKs to binaries, and Packer has no uniform "does this image exist" command. `service/ec2` is already in `go.mod` as an indirect dependency of the same SDK, so no new module is downloaded.
- **Alternatives**: The Packer binary with `amazon-ami` data sources (rejected: not uniform across builders, needs a binary and a throwaway template); Azure and GCP verifiers (rejected for v1: new modules).

## R14. Dependency-kind check location
- **Decision**: Call `ValidateDependencyKinds` from `ProcessStackConfig`, next to the unique-name check. `internal/exec` already imports `pkg/component`, so there is no cycle.
- **Risk**: A kind that is silently skipped today becomes an error. Tests with an empty registry must register the types they use. The migration note covers it.
- **Alternatives**: Where the graph is built (rejected: fails late and needs the registry in every graph test); `atmos validate stacks` only (rejected).

## R15. HCP Packer authentication
- **Decision**: A new Atmos identity kind for HCP service principals, with the client ID and the client secret from a secret source. The kind name is chosen in T065 and recorded here.
- **Rationale**: FR-007d says a read uses the source component's identity. The HCP lookup must not read `HCP_CLIENT_ID` and `HCP_CLIENT_SECRET` from the process environment.
- **Risk**: This is a new authentication feature. It is the first piece to move into its own PR if the one-PR file count passes 149.
- **Alternatives**: Read the variables from the source component environment (rejected by the user); leave HCP out of v1 (rejected).

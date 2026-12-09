# Research: Component Output Contract

Each item gives the decision, the reason, and the alternatives. Items marked **To verify** need a check in code during the first PR that touches them. The plan does not depend on their outcome, only on the stated fallback.

## R1. Where the generic function is dispatched
- **Decision**: Add one tag constant (`!output`) in `pkg/utils/yaml_utils.go` and one dispatch case in `internal/exec/yaml_func_utils.go`, next to `!terraform.state`. The handler goes in `internal/exec/yaml_func_output.go`.
- **Rationale**: `!terraform.state` is dispatched there today (`matchesPrefix(input, u.AtmosYamlFuncTerraformState, skip)`). The `skip` list already supports describe-style skipping.
- **Alternatives**: A new top-level package for the tag (rejected: the dispatch is in `internal/exec`).

## R2. Final function name
- **Decision**: `!output <component> [<stack>] <key>`. Working name.
- **Rationale**: Short, generic, matches `!terraform.output` by analogy. No per-type name (spec FR-003).
- **To verify**: The name must not clash with an existing tag or with the `output` word in `!terraform.output` parsing.
- **Alternatives**: `!component.output`, `!result`.

## R3. Reader interface and registry
- **Decision**: `OutputReader` interface in `pkg/component/output`. One implementation for each type, registered in `init()` of the type package. Lookup by component type string.
- **Rationale**: Constitution I and II. The component registry (`pkg/component/registry.go`) and the store registry are the models.
- **Alternatives**: A method on `ComponentProvider` (rejected: it widens an interface that all providers implement, including test mocks, and changes a stable contract); a `switch` on type (rejected by Constitution I).

## R4. Describe flag name and skip behavior
- **Decision**: `--resolve-outputs` on describe-style commands, with `ATMOS_RESOLVE_OUTPUTS`. It follows the existing skip behavior for YAML functions.
- **To verify**: The real name of the existing skip flag and how `describe` commands pass `skip` to `processNodesWithContext`. The new flag should reuse that path, not add a second one.
- **Alternatives**: Reuse the existing skip flag with inverted meaning (rejected: it changes the meaning of an existing flag).

## R5. `kind: container` and other kinds as dependency targets
- **To verify**: `schema.ComponentDependency.Kind` is documented as "terraform, helmfile, packer, plugin type". The graph code in `pkg/component/graph.go` and `dependencies.go` decides which kinds it accepts.
- **Decision (fallback)**: If container, helm, kubernetes or ansible are not accepted, the first PR that needs them extends the accepted set to all seven registered types. The check uses the component registry, not a fixed list.
- **Rationale**: FR-009 requires all seven as targets.

## R6. Live lookup per type
| Type | Source | Reuse |
|------|--------|-------|
| Terraform | state, as `!terraform.state` | the existing function code |
| Container | registry manifest and labels | the registry client from spec 004 (emulated plan) |
| Packer | cloud AMI lookup or HCP Packer | the Packer lookup from spec 004 |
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
- **Decision**: A check in the stack processing step that fails when two types define the same component name in one stack. It runs for every stack. It ships in its own PR with an editions review (`editions` skill), a migration note and the `major` label.
- **To verify**: How common shared names are in this repo's fixtures and examples. Run a count before the PR. The result goes into the migration note.
- **Alternatives**: Check only stacks that use the function (rejected by the user in clarification).

## R10. Ansible declared command
- **Decision**: A new key on the Ansible component, `output.command`, in the component config and in the schemas under `pkg/datafetcher/schema/`. Atmos runs it through the shell runner already used by custom commands, with the 30-second limit. It writes a JSON object to standard output.
- **To verify**: The shell runner API and how the component environment and identity are passed.

## R11. Placeholder format
- **Decision**: `<output:component/stack/key>` as a string. A test shows that it never reaches a run.
- **Rationale**: A describe command prints configuration. A visible placeholder is clearer than an empty value.

## R12. First test (PR 1)
- **Decision**: A new scenario `tests/fixtures/scenarios/describe-affected-mixed-types/` with a container, a Terraform, a Helmfile and a Packer component linked by `settings.depends_on`. A Go test runs `describe affected` on a changed file of the container component and asserts that all readers are listed.
- **To verify**: The existing scenario `dependencies-components-inheritance` already mixes types. Reuse its layout. Whether `settings.depends_on` accepts `kind` for container (see R5).

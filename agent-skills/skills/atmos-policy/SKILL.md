---
name: atmos-policy
description: "Use when selecting, authoring, or testing Atmos library policies, CEL saved-plan guardrails, policy-selected hooks, plan-based CI outputs, or provider-native policy inputs. For existing settings.validation, JSON Schema, and OPA validation commands, use atmos-validation."
---

# Atmos Policy

Use this skill for the experimental policy engine and reusable library, not for general validation
or ordinary lifecycle-hook configuration. Use `atmos-hooks` for non-policy hook definitions and
`atmos-validation` for existing JSON Schema/OPA `settings.validation` behavior.

## Establish capabilities before authoring

Check the installed version with `atmos policy --help`. Use `atmos policy check --syntax-only`
to validate the governing bundle and `atmos policy test <cases.json>` to exercise offline fixtures.

The current opt-in is `policy.d/` at the project root that `atmos.yaml` discovery selects (the working directory, then the Git root, then the nearest ancestor with `atmos.yaml`), overridden by `ATMOS_POLICY_DIR`, containing strict `atmos/v1`
`kind: Policy` documents. Inline CEL and restricted Starlark run. A Starlark predicate is a
function body over detached, read-only JSON data that must return a strict boolean; it has no
automation host, module loader, filesystem, network, or logging API. Use `engine: opa` for Rego modules or `engine: jsonschema` for schema checks. Do not migrate legacy configuration to proposed `policy:`
attachments yet.

Use central `match` selectors for instance attachments: literal labels (all), tags (any by default,
use `tags: !all [pci, sensitive]` to require both), exact component names, stacks, and component types. These use resolved
metadata from existing inheritance, not inline policy inheritance. Protect the governing directory.

Distinguish input kind, component type, and CI provider:

- `terraform.plan`: native JSON extracted privately from a saved binary plan. Evaluated after
  successful plan, including no-change plans, and again before applying the evaluated private copy.
  Implicit apply/deploy and direct destroy are rejected when plan policies are enabled.
- `operation`: lifecycle event, component type/name, stack, command, status, exit code, dry-run.
  Current integration uses existing Terraform, Helmfile, Helm, and Kubernetes hooks, plus
  `atmos docs generate` (`before.docs.generate`/`after.docs.generate`): `component_type: docs`,
  `command: generate`, `component` is the doc type (for example `readme`), and `stack` is empty.
  `action: hooks` rules dispatch hooks there too. Do not claim enforcement for Packer, Ansible,
  containers, emulators, or custom components yet.
- `plugin` (`on: plugin`): native plugin registries, packages, and local builds (`origin`, `path`, `profiles`, `operation`)
  checked before install, activation, test, publish, and sign. See `atmos-plugins` for inputs and recipes.
- GitHub Actions context: `ci.provider == 'github-actions'`, `ci.schema == 'github-actions/v1'`.
  Metadata retains allowlisted environment variable names under `ci.metadata.data`; native event
  fields remain under `ci.event.data`. No tokens or arbitrary environment variables are copied.
  Events are triggering evidence, not current reviews. Missing required data blocks.
- `atmos.affected`: deny rules run in shared affected analysis before output filtering/scheduling.
  Inputs include files, instances, component/stack groups, and structured before/after fields.
  Collection requires clean worktrees; static inventories use the active, protected discovery
  configuration on both revisions. This is not independent historical discovery or a transitive
  execution graph. Missing imports and unsupported inventory types block. Inspect before/after
  explicitly; affected rules do not accept single-instance `match` or dispatch lifecycle hooks.
- `function` and `source` rules run before configuration functions execute or guarded sources are accessed.
  Use `action: require_approval` to require a designated GitHub reviewer on the current PR head.

## Author and test

1. Start with `policy-library/<name>/`: each entry has a `README.md`, one `policy.yaml`, and
    `tests/cases.json`. Browse `/policies/library` in the matching-version documentation.
    `examples/policies/{terraform,github,lifecycle}` are demonstration bundles, not the library.
    Copy only selected manifests into a protected, flat `ATMOS_POLICY_DIR`; loading is not recursive.
2. Choose a supported input and effect. A true CEL predicate selects its effect; a false predicate
    is **not applicable**, not denial. Use `action: deny` for a violation predicate, not a safety
    predicate. `action: hooks` is supported on operation inputs.
3. Keep predicates pure. Available roots are `input`, `params`, `ci`, and `request`. Supply
    parameters with `with`. No network, shell, filesystem, clock, or automation host is exposed.
    Include `metadata.description` with the document's plain-English purpose. It is optional
    literal text, separate from the CEL `rule` and denial `reason`; catalog entries require it.
4. Treat missing, null, and unknown separately. Read Terraform `after_unknown` alongside `after`.
    Deletion includes replacement action lists. Decide whether a removal is forbidden or allowed
    remediation. Do not print plan JSON or sensitive values to explain a violation.
5. Add colocated `tests/cases.json` fixtures for each catalog entry: matching and non-matching
    inputs, threshold boundaries, null/missing/unknown data, relevant input kinds, and exact hook
    requirements. `TestPolicyCatalog` loads the actual manifests and checks combined identities.
    Demonstration bundles retain table-driven cases in `pkg/policy/library_test.go`.
6. Run targeted tests, not production applies or callbacks:

```shell
go test ./pkg/policy -run TestPolicyCatalog -v
go test ./pkg/policy -run TestSampleLibrary -v
go test ./pkg/hooks -run 'TestPolicyHooksLifecycle|TestPolicyHookFailuresBlock'
go test ./pkg/ci/... -run TestPolicySnapshot
```

Tests prove only the layers they execute. A supplied-data predicate test does not prove CI
collection, approvals, an artifact binding, or component command admission.

## Route an apply job from a saved plan

Use `action: set_outputs` on `terraform.plan` when the apply job's environment depends on a
planned resource change. This rule matches managed deletes and both replacement orders.

```yaml
apiVersion: atmos/v1
kind: Policy
metadata:
  name: deployment-routing
spec:
  policies:
    destructive:
      on: terraform.plan
      rule: >-
        has(input.resource_changes) && input.resource_changes.exists(r,
          r.mode == 'managed' && 'delete' in r.change.actions)
      action: set_outputs
      outputs:
        environment: prod-destroy
```

Enable CI outputs in the plan job. Use a nonempty map of static string values with names matching
`^[a-z_][a-z0-9_]*$`. After the plan passes policy checks, Atmos writes matched outputs through
the active CI provider. An unmatched rule emits nothing. Conflicting assignments fail the plan.

In GitHub Actions, expose the plan step's output under `jobs.plan.outputs.environment`, with the
ordinary environment as the fallback. Set the apply job's `needs: plan` and
`environment: ${{ needs.plan.outputs.environment }}`. Configure required reviewers on the
`prod-destroy` environment. If plan and apply run in separate workflows, carry the selected
environment with that component's saved plan across runs.

## Policy-selected hooks

Place hook definitions in governing `spec.hooks`, not workspace `hooks:`. Reference them from
an operation rule's `hooks` list with `ref`, `event`, `required`, and `require_success`. Local
references resolve to `metadata.name/ref`. The predicate must select the same lifecycle event
as the hook requirement. Selection happens now, not as scheduling for a later event.

Use existing hook kinds and steps. Keep conditions in the policy: this slice rejects hook-level
`events`/`when` and nested skip/background controls, and does not render hook templates or YAML
functions. Use protected executable dependencies; optional `spec.tools` pins cannot be overridden
by component dependencies. Tool configs and runtime credentials still need protection.

Set both booleans for a mandatory successful check. `required` prevents `--skip-hooks` bypass;
`require_success` forces failure propagation regardless of a hook's weaker `on_failure` setting.
Dry-run reports selections without executing. A denial is never canceled by a successful hook.
After-apply failures do not roll back completed infrastructure. Avoid callbacks without an
idempotency strategy; there is no durable replay ledger or exactly-once guarantee.

## CI and trust boundaries

Reading supplied Actions events requires no API permission. Repository checkout needs
`contents: read`. Native CI status reporting separately needs `statuses: write`. Do not recommend
`write-all`, a PAT, or a GitHub App just to enable OSS policy input. For `require_approval`, grant `pull-requests: read` so Native CI can verify current PR reviews.
Live organization-team membership is not a `GITHUB_TOKEN` workflow permission.

Protect the workflow, governing revision/directory, environment, CODEOWNERS, and executables.
The comparison base is not necessarily the governing revision. Never claim an editable checkout
is tamper-proof. Do not suggest privileged execution of fork code under `pull_request_target`.

Keep local/current-job evaluation in OSS. Cross-component/job outcome aggregation, durable
coordination, organization identity enrichment, and webhook orchestration belong to Atmos Pro.
Keep unimplemented designs in `docs/prd/policies.md`, not website docs or runnable catalog entries.
The library governs Atmos operations and consumed artifacts; do not duplicate Kubernetes admission
rules. Required external validators retain ownership of their resource-security rules.

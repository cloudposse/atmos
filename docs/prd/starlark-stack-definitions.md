# Native Starlark Stack and Component Definitions

**Date:** 2026-10-05

**Last Updated:** 2026-11-30

**Status:** Exploratory proposal — not approved for implementation

Explore whether Atmos should support defining stacks through native Starlark
objects, reusable functions, and composable capabilities. The intended audience
is stack authors and platform teams maintaining shared catalogs and automation.
The potential benefit is a coherent language for expressing infrastructure
composition while retaining Atmos's existing execution and inspection tools.

This document records an exploration, not an implementation commitment. All new
APIs and command forms below are illustrative; their names and signatures are
unsettled. Creating this PRD does not authorize building the feature.

The proposal is separate from [Starlark automation and command testing](starlark-automation-and-command-testing.md).
That work embeds scripting in automation and supports standalone executable
scripts. It does not establish native Starlark stack declarations, discovery, or
the object model proposed here.

The automation stack now includes a [shared Go service boundary](atmos-sdk.md),
extension-based interpreter registration, decoded list/describe results, and direct
step-library calls. These can inform a future stack-authoring design, but querying
existing stacks from automation does not implement native Starlark stack definitions.
Git-hook scripts are covered separately in [Git-hook steps](git-hook-steps.md).


## Problem Statement

Stack authors and platform teams use YAML imports, catalogs, inheritance, and
templates to express reusable infrastructure, but parameterized composition can
be difficult to follow when it spans several files and related components.
The exploration motivating this PRD asks whether native objects and functions
could make that work easier without losing reliable listing, validation,
provenance, and affected detection. Without an improvement, teams continue paying
the authoring and debugging cost of complex composition; adopting another language
could introduce a greater maintenance cost instead.

The evidence is the product discussion captured here and existing repository
examples, not measured customer demand. Frequency, task-completion baselines, and
support impact have not been established. The proposed spike must test the
usability hypothesis before a feature commitment.

## Goals

These are proposed evaluation outcomes, not approved release targets. Measurement
methods and thresholds are defined in [Success Metrics](#success-metrics).

1. **Stack authors:** Complete representative composition and diagnostic tasks
    faster than with the equivalent YAML, without increasing incorrect outcomes.
2. **Infrastructure operators:** Preserve resolved component behavior and existing
    identity, parent-scope, and command contracts in every compatibility scenario.
3. **CI maintainers:** Identify all expected affected components and deletions in
    the comparison fixtures, with conservative callback-related results explained.
4. **Platform maintainers:** Inspect reproducible definitions without executing
    deployment actions, and explain effective values through useful provenance.
5. **Product and engineering:** Reach an evidence-backed go/no-go decision, including
    authoring benefit, evaluation cost, tooling gaps, and ongoing maintenance burden.

## Non-Goals

- Replace YAML or migrate existing projects automatically; gradual interoperability
  is needed to evaluate the authoring model without forcing adoption.
- Build a new provisioner or resource-state engine; Terraform and existing component
  implementations remain responsible for provisioning and resource planning.
- Reimplement Ruby or TypeScript's class systems; full method injection and lookup
  semantics are premature until simpler composition proves insufficient.
- Deliver all workflow, command, hook, and global-configuration authoring in the
  initial exploration; their broader lifecycle and bootstrap contracts need separate
  scope decisions, though compatibility must be considered here.
- Guarantee arbitrary program equivalence or automatic edits to computed source
  expressions; both exceed what declaration comparison and provenance can establish.

## User Stories

Ordered by proposed evaluation priority:

1. As a stack author, I want to instantiate a shared service with explicit parameters
    so that I can reuse its configuration without tracing templated imports.
2. As a CI maintainer, I want shared-definition changes to identify affected
    instances so that I can select the appropriate components for planning.
3. As an infrastructure operator, I want to inspect stacks without running their
    deployment actions so that discovery is usable before credentials or live outputs
    are available.
4. As a platform maintainer, I want to identify which default or override supplied
    a value so that I can diagnose an unexpected configuration.
5. As a catalog author, I want inherited defaults and capabilities to remain isolated
    between instances so that configuring one service does not change another.
6. As an existing Atmos user, I want YAML and native definitions to coexist so that
    I can evaluate the feature one stack at a time.
7. As a CI maintainer, I want missing imports, conflicting definitions, and evaluation
    failures to produce errors so that a broken inventory is not reported as no changes.
8. As an infrastructure operator, I want an intentionally empty inventory to remain
    distinguishable from evaluation failure, and removed components to be reported
    without automatic destruction, so that I can review deletions deliberately.

## Requirements

Priorities below are proposed for evaluation, not an approved implementation
backlog. P0 defines the minimum evidence for a viable stack-authoring feature;
P1 identifies candidate improvements to validate next; P2 records possibilities
outside the initial scope. Detailed acceptance checks appear in
[Future acceptance scenarios](#future-acceptance-scenarios).

### Must-Have (P0)

| ID | Expected behavior and acceptance criteria | Constraints and dependencies |
|----|------------------------------------------|------------------------------|
| R1 | Authors define named stacks and components through native objects and reusable functions. Independently authored YAML, native HCL, and Starlark fixtures resolve to the same expected component (AC-01, AC-05, AC-13). | Reuse the stack processor and identity rules; dictionary-shaped configuration is not the primary authoring interface. |
| R2 | Inspection evaluates a complete, reproducible declaration graph without running actions. Unknown outputs remain references; errors cannot masquerade as an empty inventory (AC-02, AC-06, AC-10, AC-12). | Requires a restricted declaration host, tracked inputs, cancellation, and evaluation limits. |
| R3 | Affected computation combines effective declaration changes, implementation dependencies, and deletions. Attached behavior is tracked if callbacks are supported (AC-03 through AC-06). | Depends on existing affected and dependency processing; callback dependency representation remains a blocking design question. |
| R4 | Reusable configuration is isolated per instance and preserves explainable precedence. Invalid composition produces diagnostics (AC-07, AC-08). | Depends on merge semantics, source attribution, and a decision on the minimum inheritance and factory APIs. |
| R5 | Mixed YAML/Starlark projects preserve parent ownership, duplicate handling, and existing command-wrapper contracts (AC-09, AC-11). | Requires loader integration and an audit of direct YAML consumers; native queries must not silently replace subprocess results. |
| R12 | Export a constructed stack as a standalone YAML or native HCL manifest while preserving representable deferred operations, dependency edges, and policy behavior (AC-13 through AC-15). | Requires a format-aware serializer and diagnostics for values with no faithful representation. |

### Nice-to-Have (P1)

| ID | Candidate capability and acceptance criteria | Constraints and dependencies |
|----|---------------------------------------------|------------------------------|
| R6 | Executable stack files dispatch selected operations; direct invocation and ordinary CLI execution select the same component and context, and help executes no deployment callbacks. | Depends on discovery and standard-versus-file-defined verb decisions; see AC-02 and AC-11. |
| R7 | Behavioral concerns compose configuration, hooks, and commands; registration does not execute callbacks, conflicts are actionable, and implementation changes appear in affected results. | Depends on callback binding, inclusion/conflict semantics, and dependency tracking; see AC-02, AC-04, and AC-07. |
| R8 | Native object queries expose the resolved inventory without parsing CLI output, and diagnostics attribute values to declaration and call sites. | Requires defined query timing and useful provenance; see AC-08 and AC-11. |

### Future Considerations (P2)

| ID | Deferred capability and future acceptance criteria | Constraints and dependencies |
|----|----------------------------------------------------|------------------------------|
| R9 | Broader workflow and global-configuration authoring must preserve existing execution contracts and initialize without configuration/service cycles. | Separate scope decision and bootstrap design; not needed to validate stack authoring. |
| R10 | If native templates or method-extending mixins are justified, they must preserve identity and define binding, overrides, repeated inclusion, and compatibility errors explicitly. | Requires evidence that functions and abstract stacks are insufficient; Starlark supplies no native class system. |
| R11 | If selective reevaluation or persisted assemblies are added, cached and uncached evaluation must agree after transitive input and evaluator changes. | Optimize only after measuring full evaluation; cache identity must include all declaration inputs. |

## Success Metrics

No baseline has been measured. These thresholds are evaluation hypotheses, not
claims about current performance or commitments to ship. Record results at the
end of the proposed spike, using the same fixtures, machine, evaluator version,
and declared inputs for comparisons.

| Outcome | Measurement method | Proposed success threshold |
|---------|--------------------|----------------------------|
| Authoring benefit | Stack authors perform matched YAML/native tasks: instantiate a service, change a shared default, and trace an override. Record completion time and correctness, alternating task order. | Lower median completion time with no increase in incorrect results. Report participant count and small-sample limitations. |
| Compatibility | Compare normalized resolved components and run the identity, parent-scope, and wrapper acceptance fixtures. | All applicable P0 checks pass; no unexplained semantic difference. |
| Affected correctness | Compare expected and observed selections for default changes, overrides, refactors, source changes, callbacks, and deletions. | No missed expected components; helper-only equivalent refactors produce no declaration-only affected entries; conservative extras have a documented reason. |
| Inspection isolation and reproducibility | Observe attempted action/tool execution and repeat evaluation with fixed inputs. | Zero deployment-action or tool-install attempts; equivalent normalized graphs on repeated evaluation; invalid inputs fail visibly. |
| Provenance usefulness | Ask authors to identify the source and override responsible for each selected effective value. | Correct attribution for every tested value, including an overridden catalog default. |

Also report cold/warm evaluation duration and memory relative to YAML. Engineering
and product should set a performance budget from those measurements before feature
approval. There is no invented adoption, revenue, or support-reduction target for
an unapproved feature; a later pilot should establish eligible users, uptake, and
repeat-use measurements if the spike supports proceeding.

## Open Questions

Owners are roles, not assigned individuals. “Blocking” means before feature
implementation approval; exploratory prototypes may compare alternatives.

| Question | Owner | Timing |
|----------|-------|--------|
| Is the authoring benefit sufficient to justify a second stack language and its maintenance cost? | Product owner and stack authors | Blocking: go/no-go after spike. |
| How do discovery, file naming, multi-stack files, and direct execution work? Does Atmos supply verbs or do files register them? | CLI and stack-loader engineering | Blocking for R1/R5 discovery; dispatch decision before R6. |
| What is the smallest stack, component, factory, and query interface, and how does it map to existing scopes? | API design and stack-processing engineering | Blocking for the applicable interface. |
| Are concerns functions, registered capabilities, or method-extending mixins? What are their conflict, ordering, dependency, repeated-inclusion, and receiver rules? | API design and runtime engineering | Blocking before including R7; full method extension deferred. |
| Which declaration inputs are allowed, and how are remote libraries, external context, secrets, and evaluator versions tracked? | Runtime and security engineering | Blocking. |
| How are symbolic references and callback dependencies represented across resolution, serialization, and subprocess boundaries? | Runtime and affected-processing engineering | Blocking for references and any supported callbacks. |
| How far does YAML interoperability extend, and which editing, formatting, provenance, and editor features are required initially? | Stack-processing and developer-tooling engineering | Blocking for minimum interoperability and diagnostics; richer tooling can follow. |
| What evaluation-performance budget is acceptable, and when is caching justified? | Runtime engineering and product owner | Set budget after spike, before feature approval; cache strategy non-blocking. |
| When, if ever, should workflows and global configuration gain native authoring? | Product owner and configuration engineering | Non-blocking; deferred proposal. |

## Timeline Considerations

No hard deadline, staffing assignment, or release commitment has been supplied.
Suggested phases are gated rather than dated:

1. Review this exploratory PRD and choose the minimum questions the spike will test.
2. If authorized, run the isolated evaluation spike and report the success metrics,
    compatibility gaps, author feedback, and maintenance implications.
3. Make a go/no-go decision. If proceeding, resolve blocking questions, select an
    initial scope, and produce an implementation-ready specification and estimate.
4. Consider a limited mixed YAML/Starlark pilot before broader rollout; use its
    results to decide whether P1 improvements or P2 proposals are warranted.

The work depends on the existing Starlark automation runtime, stack loader,
affected/dependency processing, and CLI contracts. It requires coordination among
their maintainers; no external-team delivery dates are assumed. Adding scope after
approval should trigger an explicit scope and schedule review.

## Proposed authoring experience

A catalog can export an abstract stack with shared configuration. This example
uses `.star` for the library and `.stack` for the entry file. The discovery suffix
is still an open question.

```python
# defaults.star
base = stack.new("defaults", type = Abstract, vars = {
    "region": "us-east-1",
    "tags": {"team": "platform", "stage": "default"},
})
```

```python
# prod.stack
defaults = module.load("./defaults.star")

prod = stack.new("prod", inherit = defaults.base, vars = {
    "tags": {"stage": "prod"},
})
network = component.new("network", stack = prod, kind = "terraform", component = "vpc")
foo = component.new("foo", stack = prod, kind = "terraform", component = "services/app")
foo.vars(replicas = 2 * 3, vpc_id = network.output("vpc_id"))
```

The first argument to each constructor is the Atmos instance name.
`stack.new("prod")` is sufficient for an empty concrete stack. The proposed
`type = Abstract` marks a reusable stack whose configuration participates in
inheritance and whose name stays out of deployable inventory. The concrete
stack inherits the region and team tag and sets its own stage tag.

For `component.new`, `stack` identifies the owning stack, `kind` selects the
registered component type, and `component` identifies its implementation.
For example, the network instance above maps to
`components.terraform.network` with `metadata.component = "vpc"`.
The same constructor should support other registered kinds. The existing automation
function `components.get(name, stack, type)` looks up an existing instance.
The declaration host registers each new instance with its owner and returns
a handle for configuring it or referencing its outputs.

### Executable stack file

The shebang selects Atmos as the interpreter. Arguments following the filename
belong to the script. A standalone automation script can already expose
`plan` and `apply` for a discoverable stack by wiring its own handler:

```python
#!/usr/bin/env atmos
# storefront
def main(args, flags):
    operations = {"plan": "plan", "apply": "deploy"}
    verb = args["operation"]
    if verb not in operations:
        fail("Expected plan or apply")
    atmos.stack(operations[verb], flags = {"stack": "prod"})

cli.command(
    description = "Plan or deploy the storefront",
    args = [cli.arg("operation")],
    run = main,
)
```

`./storefront plan` invokes `main`, which calls `atmos stack plan --stack prod`.
`./storefront apply` invokes the same handler and selects `atmos stack deploy
--stack prod`. The script defines the alias. Use `./storefront --help` for
usage. A later deploy does not implicitly consume a previously saved plan.
[Executable scripts](../../website/docs/automation/standalone-cli-apps.mdx)
and [stack command wrapper](../../website/docs/functions/automation/atmos.stack.mdx)

For native Starlark declarations, test this wrapper against a separate discoverable
`prod` declaration first. The wrapper starts a child Atmos process that resolves
the stack from project configuration. A single file that both constructs a stack
and exposes commands needs an explicit registration and inventory handoff.
During discovery the declaration host must never invoke the CLI callback,
including when the lifecycle runner's children reload the inventory. During
direct invocation, dispatch only the selected handler. Starlark already exposes the host command catalog through `atmos.*` and
translates flags for the selected command path. Standalone `cli.command` already
parses script-declared inputs with Cobra and Atmos's standard flag parser.
Reuse these bindings for stack-file execution. The file chooses which registered
lifecycle commands to expose and binds their inventory. A caller passing
`plan --component=storefront-cdn --dry-run` should get the same selection,
flag validation and dry-run behavior as `atmos stack plan` against that stack.
Standalone scripts now expose bound lifecycle methods on concrete stack
objects created with `stack.new(name, config = {...}, vars = {...})`. In the storefront example, the script can expose its own verb names
and bind each directly to the corresponding method:

```python
prod = stack.new("prod")

def main(args, flags):
    operations = {"plan": prod.plan, "apply": prod.deploy}
    operation = operations.get(args["operation"])
    if operation == None:
        fail("Expected plan or apply")
    return operation()
```

The same `cli.command(..., run = main)` registers the handler. A script with a
fixed operation can call `prod.plan()` directly. Each method binds the stack
selector and dispatches through the existing lifecycle command and flag parser.
For example, `prod.plan(flags = {"component": "storefront-cdn"})` selects a
component within that stack. Reject a caller-supplied `stack` flag because the
receiver already selects it. Keep `apply` as a script alias for `deploy`.

Method lookup is inert. Invoking a lifecycle method requires an execution
callback and a concrete stack. Help skips the run callback. The runner and its children read the same
content-verified snapshot of the computed declarations. Imports and other
project manifests continue to use the project loader. Native discovery of
Starlark manifests and revision-backed affected selection remain proposed.
[Catalog binding](../../pkg/script/starlark/stdlib/atmos/module.go) ·
[Standalone command parser](../../cmd/standalone_command.go)

`network.output("vpc_id")` would construct a symbolic reference, not read live
Terraform state during declaration. It would preserve the producing component,
output name, and dependency relationship until execution can resolve the value.
The graph must be discoverable without deployment-time outputs deciding which
components exist.

### Evidence from a standalone script and real lifecycle children

A local diagnostic used a standalone Starlark script to compute six replicas,
serialize an ordinary manifest under the existing stack base, and invoke the
registered `stack plan` command. A custom component plan handler printed its
resolved configuration. Both candidate manifests defined `script/prod/app`.
This experiment used the existing manifest loader and no infrastructure provider.

| Invocation | Observed result |
|---|---|
| Default project discovery | The component child read one replica from the original manifest. |
| Set `ATMOS_STACKS_INCLUDED_PATHS` for the child to select the generated manifest | The child read six replicas. Its extensionless import still resolved against the project stack base. |
| Add a required cross-stack dependency and select only the generated parent | Graph construction failed with the missing target `script/shared/upstream`. |
| Also include the shared stack and request dependency expansion | The shared child ran first, then the consumer read six replicas. |
| Have the upstream test handler edit the generated declaration before the consumer starts | The consumer read the edited value of 99, even within the same successful plan invocation. |

For native loading, give the graph builder and every component child the same
declaration inputs for the duration of one invocation. Spike two implementations:
a source snapshot including transitive declaration modules, or a normalized
inventory carrying parent scopes, provenance and symbolic references. A
content-checked reload that fails if sources change is also a possible first
implementation. Keep runtime state and secret lookups deferred until the
component needs them. Preserve project-wide dependency discovery and evaluate
BASE and HEAD from their respective revisions for affected selection. A
temporary manifest and a replacement discovery glob demonstrate the process
boundary but do not establish those guarantees.

## Evaluation and shared model

The proposed boundary is:

```text
YAML and native HCL ------+
                          +--> shared stack model --> inspection and validation
Starlark declarations ----+            |
                                      +--> affected selection --> execution
```

The shared model would retain named components, effective configuration, symbolic
references, dependencies, parent ownership, and source provenance. Its exact
representation and the integration point in the current loader remain open.
Starlark should reuse Atmos processing semantics rather than create an independent
definition of inheritance or component execution.

Declaration evaluation would allow computation and tracked module/file inputs.
It would not expose unrestricted process execution, deployment operations, tool
installation, or live network lookups. Merely reusing the automation runtime's
full capability set would violate this boundary. Cancellation and evaluation
limits need to apply to entry files and their imports.

Callbacks may be registered during declaration, but deployment hooks and action
bodies run only during the selected operation. After declaration and resolution,
the graph should be stable for inspection and selection. Secrets and remote
outputs should remain references where possible; introspection must preserve
existing masking behavior.

Reproducibility requires recorded inputs and compatible evaluator semantics.
Versioned modules and tracked files must be resolved from each revision being
evaluated. Any external context must be explicit and held constant or supplied
as versioned snapshots; it must not silently depend on the current shell or cloud
environment. A persisted assembly or cache is optional, not required for an
initial experiment. Any cache would need to account for transitive inputs and
runtime versions.

### Identity and parent ownership

Preserve [Stack Name Identity](stack-name-identity.md): explicit name, name
template, name pattern, then filename determine one canonical identifier. The
illustrative `stack.new("prod")` supplies an explicit name; moving a file must not
silently change that identity. Component comparison uses canonical stack name,
component type, and component instance name, independently of helper names or
source locations. Renaming infrastructure identities is a separate concern from
refactoring source code.

Preserve [parent-scoped stack composition](top-level-stack-composition.md):

- Peer parent manifests resolve their imports and defaults independently. Sharing
  a logical stack identity does not deep-merge their global configuration.
- Inherited bases must be available in the owning parent's import graph, not
  discovered implicitly through another parent.
- Equivalent duplicate components remain valid under existing comparison rules,
  with the lexically first parent selected as canonical source. Conflicting
  duplicate definitions remain errors identifying the conflicting parents.

Mixed YAML/Starlark discovery must maintain those rules. The meaning of duplicate
definitions within one Starlark parent is a separate open design question.

## Imports, inheritance, catalogs, and concerns

These operations have different jobs:

| Concept | Proposed meaning |
|---------|------------------|
| Module loading | Bring reusable symbols into scope without implicitly registering components in a caller's stack. |
| Abstract stack | Export reusable configuration for explicit inheritance in another stack. |
| Catalog factory | Instantiate named components, potentially including related components and references. |
| Component template | Optional reusable base definition corresponding to abstract component patterns. |
| Behavioral concern | Compose capabilities such as hooks, validation, commands, and their configuration. |

### Loading definitions and instantiating components

```python
# catalog.star
def web_service(stack, name, replicas = 2):
    app = component.new(name, stack = stack, kind = "terraform", component = "services/app")
    app.vars(replicas = replicas)
    return app
```

```python
# prod.stack
catalog = module.load("./catalog.star")

prod = stack.new("prod")
foo = catalog.web_service(prod, "foo", replicas = 3)
bar = catalog.web_service(prod, "bar")
```

The existing [`module.load(path)` API](../../website/docs/automation/reference/execution-model.mdx)
returns a namespace of public globals and accepts computed paths. The proposed declaration
host should record each resolved module as a transitive input for affected detection.
Loading a library exposes its exports. Calling a factory or inheriting an exported stack
is what contributes configuration to the consuming stack.
Function arguments replace many templated-import use cases. Local module paths
should follow the existing file-relative Starlark loading convention. Cycles and
missing imports need actionable diagnostics. Remote libraries would need pinned,
tracked resolution; importing configuration still does not supply the referenced
Terraform or other component source code.

### Catalog objects and public outputs

Pulumi component authors choose the constructor arguments and outputs that
consumers see. The caller gives an instance a logical name, supplies its inputs,
and can pass resource options separately. For Atmos, try a catalog function with
named domain arguments and a narrow return value. The factory can select the
component kind and implementation once for every caller. [Pulumi component example](https://www.pulumi.com/docs/iac/concepts/components/#example-consuming-a-component)

```python
# platform.star
def network(name, stack, cidr):
    instance = component.new(name, stack = stack, kind = "terraform", component = "vpc")
    instance.vars(cidr = cidr)
    return struct(vpc_id = instance.output("vpc_id"))

# prod.stack
platform = module.load("./platform.star")
prod = stack.new("prod")
shared = platform.network("network", stack = prod, cidr = "10.0.0.0/16")
api = component.new("api", stack = prod, kind = "terraform", component = "services/api")
api.vars(vpc_id = shared.vpc_id)
```

Here `shared` is a Starlark binding and `network` is the registered Atmos
instance. The returned struct exposes one symbolic output. A factory could
declare several instances the same way. Only the underlying instances appear
in inventory or acquire a provisioner lifecycle. Try renaming `shared` and
moving the factory between modules. Stack identity, component state selection,
and the edge from `network` to `api` should survive both edits.

Keep three relationships explicit. The `stack` argument selects the owner,
`inherit` selects a configuration base, and passing an output creates a data
dependency. Keep ordinary Atmos component dependencies available for ordering
without a transferred value. At export, preserve both the lookup and the edge
even when the target needs a separate dependency declaration.
[Pulumi parent relationships](https://www.pulumi.com/docs/iac/concepts/resources/options/parent/)
and [input and output dependencies](https://www.pulumi.com/docs/iac/concepts/inputs-outputs/)

### Worked example — an online store

The store runs at `shop.example.com`. Its catalog definition fits on one line:

```python
shop = platform.website("storefront", stack = prod, domain = "shop.example.com")
```

The factory declares the hosting and delivery components, wires their dependency,
and exposes the public URL as `shop.url`. Reading the stack can identify the
components and the URL reference even before the site is live.

| What the store team wants | How Atmos represents it |
|---|---|
| Serve the store at `shop.example.com`. | Configuration. The domain belongs to the site across deployments. |
| Check that the homepage loads after every rollout. | A lifecycle hook. The hosting component runs the check after deploy. |
| The sale ended, but shoppers still see the old sale page. Clear its cache now. | A component action. An operator selects the store and the page once. |

If the factory names its Terraform delivery instance `storefront-cdn`, its
implementation could publish a `clear-cache` action. Under the proposed CLI:

```shell
atmos terraform actions run storefront-cdn clear-cache -s prod -- --path /sale
```

The next deploy checks the homepage again. It has no instruction to clear
`/sale` again. For the spike, record calls to the cache handler. Expect zero
during stack discovery, export and action help, then one for the explicit run
with the selected stack, instance and path. [Component action proposal](component-commands.md)

### Inheritance and merge order

Start the spike with one explicit parent per stack. Resolve the parent's
configuration first, then apply the child's declaration through the existing
Atmos merge rules. Nested maps retain keys contributed by either layer and
the child's scalar wins on conflict. Lists follow the applicable Atmos list
merge strategy. Component-local overrides keep their existing precedence.
Preserve the source of each contribution for provenance. Reusing a library
object in two stacks must leave both children independent.

Existing YAML abstract components and their inheritance rules remain the
baseline for component reuse. A catalog factory can instantiate one or more
components in the proposed model. Multiple stack parents and a dedicated
abstract component constructor remain design questions for the spike.

### Exporting the constructed stack

```python
manifest = prod.export(format = "yaml")
hcl_manifest = prod.export(format = "hcl")
```

The proposed method takes a required keyword argument and returns a string for
one logical stack. Compose its stack imports and inherited declarations into a
standalone manifest. Component implementations, declared dependencies and
deferred external lookups retain their identities. Export needs neither an
output path nor provisioner credentials.

| Input to export | Required behavior |
|---|---|
| Starlark arithmetic, loops and factories | Emit the resulting declarations and literal values. For the example above, emit six replicas. |
| Deferred Atmos operation with matching target semantics | Preserve it as a native expression. A Terraform state lookup of `.vpc_id` from `network` in `prod` can be written as `!terraform.state network prod .vpc_id` in YAML or `atmos::terraform::state("network", "prod", ".vpc_id")` in HCL. |
| Generic component output | Retain the producing stack, component kind, instance, output and dependency edge. Choose a target expression only if it represents that producer's lookup semantics. |
| Runtime callback or reference with no faithful encoding | Fail the whole export. Report the stack, component, field path and unsupported value. Never invoke the callback or fetch a current output to produce a literal. |

Two CLI operations serve different authoring tasks:

| Operation | Input and filesystem behavior |
|---|---|
| `atmos stack convert stacks/prod.yaml --to hcl` | Translate one named source file, preserving imports. Stdout is the default. An explicit output path selects the destination. [Source conversion command](../../website/docs/cli/commands/stack/stack-convert.mdx) |
| Proposed `atmos stack export --stack prod --format hcl` | Select a logical stack through the ordinary inventory and use the same serializer as the object method. Print the standalone manifest to stdout. |

Neither operation implies renaming sources, changing discovery, or rewriting
other files' imports. If YAML and HCL parents both contribute to the selected
stack, export uses the existing parent-ownership and duplicate-component rules.
A conflict must identify the contributing parents. Filename and extension do
not decide which definition wins. The proposal adds no conversion mode to
`atmos stack config`.

### Component lifecycle hooks

Treat existing manifest hooks as part of format parity. A proposed
`component.hook(name, spec)` adds one entry to the owning component's `hooks`
map. The hook name is its ordinary manifest key. A catalog factory can use the
same method. For example, a factory can attach the existing owner check to the
component it constructs:

```python
api.hook("require-owner", {
    "events": ["before.terraform.plan"],
    "kind": "step",
    "type": "script",
    "on_failure": "fail",
    "with": {
        "interpreter": "starlark",
        "script": """if not ctx.component.vars.get("owner"):
    fail("Set an owner before planning " + ctx.component.name)
""",
    },
})
```

Declaration and export carry the script as data. Only the existing hook runner
evaluates the body, with the selected instance in `ctx.component` and the
canonical event in `ctx.hook.event`. The event registry, edition-specific
validation, hook kinds, `when`, retries, failure handling and skip controls
apply exactly as they do for a YAML-authored component. Stack defaults and
component overrides merge by the existing manifest rules. The same contract
applies to other component kinds that emit lifecycle events, such as Helm's
`after.helm.apply`. [Component hook reference](../../website/docs/stacks/hooks.mdx)

A regular hook declaration, including its script text, can be exported and
reloaded in YAML or native HCL. Passing a live Starlark function as the hook
body is a separate design question. A closure can capture values that have no
manifest representation. An exporter encountering one must report the hook's
field path before emitting output.

### Behavioral mixins from a language perspective

Ruby modules compose methods into a class's lookup chain. Rails concerns also
support inclusion-time declarations and dependencies on other concerns.
TypeScript's documented mixin pattern extends a base class with state and methods.
These mechanisms compose behavior, not simply configuration values. See the
official sources in [Prior art](#prior-art).

An abstract stack can supply defaults such as production settings.
Reserve “mixin” or “concern” for capabilities such as observability or backup.
For a Terraform component, a catalog helper could enable metrics and attach
a named plan hook through the same lifecycle API used elsewhere in a stack:

```python
def observable(component):
    component.vars(metrics_enabled = True)
    component.hook("check-observability", {
        "events": ["before.terraform.plan"],
        "kind": "step",
        "type": "script",
        "with": {
            "interpreter": "starlark",
            "script": "if not ctx.component.vars.get('metrics_enabled'): fail('Enable metrics before planning')",
        },
    })

observable(foo)
```

Calling the helper registers one manifest hook. The existing hook runner executes
its step when the named event fires. An operator-invoked command such as
`logs` would be a component action with its own explicit invocation.

Starlark has no native classes or inheritance. Composable functions operating on
host-defined objects fit the language. Full method injection, such as a concern
adding `foo.healthcheck()`, would require Atmos-owned binding and lookup semantics.
Method precedence, explicit behavioral overrides, repeated inclusion, concern
dependencies, and receiver compatibility remain open. Configuration's “last value
wins” rule must not silently become a rule for replacing executable behavior.

### YAML interoperability

An explicit bridge such as `prod.include_yaml("catalog/network")` could preserve
existing YAML imports, contexts, abstract components, and provenance. The spelling
and direction of interoperability remain open, including whether YAML may import
a Starlark-produced declaration. A bridge must not treat Starlark source as YAML
or silently reinterpret import paths. Migration should be possible one stack or
catalog at a time.

## Affected computation

Evaluate declarations at BASE and HEAD, then compare stable component identities,
effective configuration, and dependency relationships. Combine those differences
with component implementation changes and declared file/folder dependencies,
using the existing [component dependency model](component-dependencies.md).
Both graphs are relevant for removals and changed relationships.

| Change | Proposed interpretation |
|--------|-------------------------|
| Helper default changes from two replicas to three | Components using that default are affected; an instance explicitly requesting five remains unchanged. |
| Helper is refactored but produces equivalent declarations | Reevaluation is required, but source movement alone does not make those declarations affected. |
| Component implementation or declared input file changes | Existing source/dependency detection still applies even if declarations are identical. |
| Component or entire stack disappears | Report deletion, retaining the existing [deleted affected behavior](describe-affected-deleted-detection.md). Do not automatically destroy it. |
| Upstream component is affected | Dependent expansion can select consumers as potentially affected; it does not prove their resolved output values change. |
| Hook declaration changes | Preserve the existing affected section policy. A hook-only manifest change is excluded by default. With hooks selected for comparison it reports as `stack.hooks`. Changes to implementation files can independently match source or file dependencies. |

Library-load dependencies and infrastructure dependencies are different graphs.
A library change invalidates evaluation of its users. A component output reference
describes a relationship between deployed components. They should not be treated
as interchangeable reasons for deployment.

An initial experiment can evaluate all definitions at both revisions. Selective
reevaluation is an optimization that requires transitive module, file, and other
input tracking. Comparisons should exclude incidental source paths and provenance
while preserving semantically meaningful identity and configuration.

Callbacks cannot be compared only by name. A conservative approach is to track
their defining modules and transitive imports, together with bound declaration
inputs; the precise representation remains open. This can produce false positives.
Arbitrary action bodies do not reliably reveal which components they may operate
on, so global commands need explicit associations or conservative treatment.

Syntax errors, import failures, incompatible evaluation, or unavailable required
inputs must produce diagnostics rather than an empty “nothing affected” result.
The feature does not promise to determine arbitrary program equivalence.

Keep three questions distinct:

| Operation | Question |
|-----------|----------|
| Affected selection | Which components need consideration because these revisions differ? |
| Provisioner plan or preview | What resource changes would the selected provisioner perform? |
| Drift detection | What has changed in the deployed environment? |

An affected component may legitimately produce an empty Terraform plan.

## Compatibility and broader surface

| Surface | Direction and unresolved work |
|---------|-------------------------------|
| Discovery, list, and describe | Discover native definitions through the shared loader and inspect the resolved model without running actions. File extensions, include/exclude patterns, and multi-stack files need design. |
| Component execution | Reuse provisioner lifecycles, authentication, hooks, environment handling, cancellation, and stack selection. Direct file invocation must carry the same context. |
| Policies | Apply existing function and component policies at the same evaluation and operation boundaries as YAML and HCL. Preserve deferred operation identity across export and reload so policy can still inspect it (AC-15). |
| Validation | Validate both declaration evaluation and resolved configuration. Preserve meaningful template/function processing controls and source diagnostics. |
| Provenance | Retain declaration sites, factory call sites where useful, and contributing layers so users can explain effective values. |
| Source editing and formatting | Computed values have no general inverse edit. Define clear unsupported cases or explicit override workflows for stack set/delete operations; Starlark formatting needs separate support. |
| Imports and inheritance | Support gradual YAML interoperation without changing parent scope, identity, or duplicate rules. Keep module loading distinct from configuration merging. |
| Dependencies and affected | Preserve existing dependency selection and deletion handling; add tracked definition and behavior inputs where necessary. |
| Integrations and tooling | Audit CI, external stack consumers, auth-default discovery, completion, LSP, and direct YAML readers; supporting the main loader alone does not establish parity. |
| Workflows, hooks, and custom commands | Explore native construction of existing definitions and explicit registration of callbacks. Execution and serialization contracts remain open. |
| Global configuration | Starlark-authored configuration analogous to atmos.yaml is a further possibility. Bootstrap must avoid depending on services or command registries that configuration itself creates. |

### Custom component kinds and implementation source

The proposed constructor accepts a registered kind and the manifest fields
valid for that kind. Test a `config` keyword for sections without a dedicated
method. This lets a project use a new manifest field without waiting for a new
Starlark method. Map keys have the same spelling and scope as in the manifest.
Validate the resulting declaration with the usual schema and kind-specific
checks. If two constructor arguments set the same field, report the field and
both inputs. For example, `component` and `config.metadata.component` both
select the implementation.

```python
dev = stack.new("dev")
app = component.new("deploy-app", stack = dev, kind = "example", config = {
    "vars": {"app_name": "myapp", "version": "1.0.0", "replicas": 1},
    "env": {"APP_VERSION": "1.0.0", "DEPLOY_REGION": "us-east-1"},
})
weather = component.new("weather", stack = dev, kind = "terraform", config = {
    "source": {"uri": "../demo-library/weather"},
    "provision": {"workdir": {"enabled": True}},
    "vars": {"location": "San Francisco"},
})
```

For `deploy-app`, the project supplies the `example` base path and the command
with `component.type: example` in `atmos.yaml`. Running
`atmos example deploy-app --stack dev` should receive the same variables,
environment, component directory and invocation context as the YAML instance.
The declaration alone grants no lifecycle handlers or output reader. Check
available operations through the existing dispatch path. Component-local actions
and their discovery remain a separate proposal. [Custom kind fixture](../../examples/custom-components/)
and [component actions PRD](component-commands.md)

For `weather`, declaration, inventory and standalone export must work before
source materialization. Preserve the original URI, its resolution base, the
requested version, path filters, retry and cache TTL where supplied. Loading a
catalog relative to its calling Starlark file must never rebase the component's
source URI against that library. The usual preparation path resolves the source
and chooses the target directory when an operation needs files. An export moved
to another project still needs the corresponding source and project configuration.
[Source fixture](../../examples/source-provisioning/), [source normalization](../../pkg/provisioner/source/extract.go)
and [provisioning capabilities by kind](../../website/docs/stacks/components/provision/index.mdx)

### Manifest surface to exercise in the spike

Use the embedded manifest schema and registered handlers to build the compatibility
matrix. For each applicable field record its scope, a fixture and a normal command
that observes it. Classify gaps as unsupported by the underlying kind, explicitly
deferred by the Starlark proposal, or a parity defect. A field accepted and dropped
during declaration or export is a defect. [Atmos manifest schema](../../pkg/datafetcher/schema/atmos/manifest/1.0.json)

| Surface | Observable contract |
|---|---|
| Catalogs, locals and composition | Exercise conditional imports, context, stack and kind defaults, abstract component bases, overrides and list merge settings. Keep library-local variables lexical. Preserve declaration provenance and the existing visibility rules for manifest locals. Exercise existing compositions and workflows as manifest data. New native workflow APIs remain separate. |
| Identity, metadata and selectors | Compare stack names, implementation aliases, component types, labels, tags, enabled/locked flags and abstract instances. List and select the same runnable inventory. A library refactor must leave Terraform workspace and backend selection stable. |
| Custom and native operations | Exercise one command-backed custom kind and non-Terraform native kinds with distinct operations, such as Helm diff and Kubernetes render. Preserve plugin-owned configuration and diagnostics. A declared kind or custom command name alone does not imply support for deploy, destroy or outputs. |
| Source, workdir and vendoring | Compare local and versioned remote source declarations, including URI shorthand and object form. Preserve workdir overrides, cache and refresh behavior. Keep vendoring commands and lockfile writes explicit. Verify the two stacks running one implementation get the isolation specified by the existing provisioner. |
| Backend, providers and generated files | Keep backend configuration, remote-state lookups and optional backend bootstrap distinct. Preserve provider settings, tool versions, workspace overrides, mocks and generated file declarations. Check the generated varfiles and backend selection in a disposable local fixture. Export must create no backend, generated files or state. |
| Authentication, secrets and policies | Preserve component identity selection, target authentication, environment inheritance and deferred secret/store references. Test a denied operation before dispatch and check exported manifests and diagnostics for secret leakage. |
| Lifecycle and execution settings | Preserve tool or command selection, hooks, retries, timeouts and applicable kind-specific settings. Compare command arguments, working directory, environment and failure result through the same runner. |
| DAG, affected and integrations | Exercise explicit cross-kind and cross-stack dependencies, file and folder changes, and deletion. Distinguish catalog changes from implementation source changes. Compare graph edges, affected selection and provenance through normal CLI entry points. Carry integration settings such as validation and CI metadata through export. |

### Existing command wrappers versus native queries

Today, Starlark `atmos.list(...)` wraps an Atmos CLI invocation and returns a
process result. It could discover Starlark-defined stacks once the invoked CLI's
loader supports them. In-memory declarations in the caller would not automatically
be visible to that subprocess; discovery or explicit context transfer is required.

A native query interface returning component objects is a separate proposal. An
illustrative `prod.components()` could query a completed declaration graph, while
a registry query could address multiple stacks. Neither requires silently changing
the return type or behavior of existing `atmos.list` calls. Query timing must avoid
recursively loading the inventory while that inventory is still being declared.

## Prior art

These are design lessons and recommendations for Atmos, not claims that the
systems provide an interchangeable Git-based affected implementation.

- **AWS CDK:** Synthesis produces a reusable assembly that supports inspection and
  deployment. This suggests an inspectable boundary behind native authoring.
  Cached lookup context illustrates how external inputs can be made reproducible;
  construct-derived logical IDs illustrate refactoring hazards. Its ordinary diff
  baseline is deployed stacks, distinct from comparing two Git revisions.
  Sources: [cloud assemblies](https://docs.aws.amazon.com/cdk/v2/guide/toolkit-library-configure-ca.html),
  [context and best practices](https://docs.aws.amazon.com/cdk/v2/guide/best-practices.html),
  [identity](https://docs.aws.amazon.com/cdk/v2/guide/identifiers.html),
  [diff](https://docs.aws.amazon.com/cdk/v2/guide/ref-cli-cmd-diff.html).
- **Pulumi:** Native inputs and outputs carry dependency information. Resources
  created inside apply callbacks can be absent from preview when outputs are
  unknown, motivating a complete declaration graph before execution. Atmos can
  adopt symbolic references while retaining its existing provisioners.
  Sources: [inputs and outputs](https://www.pulumi.com/docs/iac/concepts/inputs-outputs/),
  [apply limitations](https://www.pulumi.com/docs/iac/concepts/inputs-outputs/apply/),
  [engine model](https://www.pulumi.com/docs/iac/guides/basics/how-pulumi-works/).
- **Bazel:** Loading, analysis, and execution are separate phases. Functions can
  expand into declarations while actions remain deferred. This is a useful
  Starlark model for building inspectable graphs.
  Source: [evaluation model](https://bazel.build/extending/concepts).
- **Ruby/Rails and TypeScript:** Behavioral composition is broader than merging
  defaults. Borrow explicit capability composition while making conflicts and
  lifecycle effects visible.
  Sources: [Ruby modules](https://docs.ruby-lang.org/en/master/Module.html),
  [Rails concerns](https://api.rubyonrails.org/classes/ActiveSupport/Concern.html),
  [TypeScript mixins](https://www.typescriptlang.org/docs/handbook/mixins.html).
- **Starlark:** Functions and host-defined data types support a native domain API;
  the language does not supply a class system. Shared module freezing also makes
  mutable global configuration builders a poor composition contract.
  Sources: [language and embedding overview](https://github.com/google/starlark-go),
  [implementation and freezing](https://github.com/google/starlark-go/blob/master/doc/impl.md).

## Alternatives and Risks

Alternatives include keeping YAML definitions with Starlark only for automation,
generating YAML as a separate build step, or adding native declarations with a
shared resolved model. Generating YAML is simpler to integrate but adds artifact
management and provenance problems. A fully programmable application framework
offers more flexibility but expands lifecycle, dependency, and bootstrap concerns.

The central risks are a larger public API, hidden composition effects, incomplete
source tooling, expensive evaluation, nondeterministic inputs, and behavioral
changes missed by configuration-only comparison. A useful prototype must measure
these costs alongside authoring improvements.

## Proposed evaluation spike

Use the existing [demo-context stack family](../../examples/demo-context/stacks/)
as the baseline: it contains shared defaults, a catalog, regional mixins, and
environment-specific declarations. Preserve actual resolved values even where
filenames are only conventions. Add isolated experimental cases for a symbolic
component dependency and a behavioral concern, which the baseline does not cover.

Compare native authoring with YAML for readability, effective configuration,
diagnostics, provenance, refactoring, and evaluation cost. Exercise both revisions
after an inherited default changes, a helper-only refactor, a callback change, and a deletion.
Keep baseline fixtures intact and do not deploy infrastructure for the experiment.

The spike should produce a go/no-go recommendation and a smaller proposed API,
not commit to replacing all Atmos configuration. It is future work, not part of
the documentation change introducing this PRD.

## Future acceptance scenarios

These scenarios evaluate a future prototype; they are not claims of implemented
support or tests required for this documentation-only change.

- [ ] **AC-01:** Equivalent YAML and Starlark inputs resolve to equivalent component
  behavior, allowing format-specific provenance differences.
- [ ] **AC-02:** List, describe, validation, help, and affected evaluation never
  execute deployment callbacks or install tools merely to discover definitions.
- [ ] **AC-03:** Changing a shared default affects its consumers while explicit
  overrides remain stable; an equivalent helper refactor causes no
  declaration-only affected entry.
- [ ] **AC-04:** Component source, attached callback code, transitive callback
  modules, and bound callback inputs are considered even when ordinary
  configuration is unchanged. Callback cases apply when that capability is included.
- [ ] **AC-05:** Moving declarations between helper files preserves explicit
  stack/component identity; removals are reported without automatically
  scheduling destruction.
- [ ] **AC-06:** Symbolic output references remain inspectable without live state
  and contribute dependency edges; dependent selection reports potential impact
  accurately.
- [ ] **AC-07:** Reusing an abstract stack or supported concern never mutates another
  instance. Conflicts, cycles, missing imports, and unsupported applications have
  actionable diagnostics.
- [ ] **AC-08:** Provenance explains a default and its override, including useful
  declaration and call-site locations; computed source edits do not silently
  corrupt code.
- [ ] **AC-09:** Mixed YAML/Starlark parents preserve independent scope, equivalent
  duplicate handling, canonical ownership, and conflicting duplicate errors.
- [ ] **AC-10:** Repeated evaluation of the same revisions and declared inputs is
  reproducible. Missing inputs, evaluation failures, and resource limits fail
  visibly rather than appearing as an empty inventory or no affected components.
- [ ] **AC-11:** Existing subprocess-based command wrappers retain their contracts.
  Native object queries and direct file execution, if included, use a clearly
  defined stack context consistent with ordinary CLI selection.
- [ ] **AC-12:** A successfully evaluated empty stack or inventory is distinguishable
  from a load failure and follows existing empty-result behavior. Deleting the last
  component remains visible in the base/head comparison.
- [ ] **AC-13 — Format equivalence.** Extend the [shared format test](../../internal/exec/stack_manifest_source_test.go)
  with an independently authored Starlark fixture. Resolve the same named component
  from YAML, native HCL, Starlark, and both exported manifests. Compare each with
  an explicit expected identity, variables, overrides, and dependency targets.
  Check provenance against each fixture's own sources.
- [ ] **AC-14 — Export without state.** Give the producer no live state. Reload
  both exports and inspect the deferred lookup and producer-to-consumer DAG edge
  before resolving outputs. The CLI and method agree for the same format. A
  callback without an encoding fails with its field path and emits no partial manifest.
- [ ] **AC-15 — Policy parity.** Run the same allowed and denied operations through
  the ordinary policy entry points for each format, including a reloaded export.
  Assert the same verdict and, for a denied lookup, zero calls to its backend.
- [ ] **AC-16 — Lifecycle hook parity.** Run the [existing owner-check scenario](../../tests/test-cases/starlark-examples.yaml)
  from a Starlark declaration and from each reloaded export. Inspection and export
  run zero hooks. A provider-free plan runs the hook once for the owned component.
  An empty owner blocks the plan through the same failure policy. Override a named
  inherited hook and verify the effective hook count and configuration against YAML.
- [ ] **AC-17 — Custom kind.** Use the `example deploy-app` registration from the
  existing fixture unchanged. Compare command output and inherited environment from
  YAML, Starlark and both exports. Verify the same kind, instance and operation
  diagnostics through dispatch. No additional component type registration occurs
  on declaration or reload.
- [ ] **AC-18 — Source preparation.** Inspect and export the local and versioned
  remote fixtures with an empty cache and a recording fetcher. Assert zero source
  fetches and zero workdir writes. Run a provider-free operation on the local
  source in two stacks, then verify file contents, per-instance directories and
  state selection against YAML. Exercise a remote version change and fetch failure
  with a test transport, including retry and error propagation.
- [ ] **AC-19 — Surface audit.** Run the matrix against independently authored
  fixtures before claiming parity for a kind. Include a generated-file comparison,
  a denied operation, and a source-only affected change. Identify every unsupported
  field by its manifest path and the affected operation.
- [ ] **AC-20 — Repository commands from a clean checkout.** Run `atmos describe affected`
  across two revisions where only a transitively loaded catalog changes. Read each
  revision's own modules, compare a consumer with an overridden sibling, and check
  hook-only changes under default and opt-in section policies. No entry script
  needs to be invoked beforehand. [Affected comparison](../../internal/exec/describe_affected_utils.go)
- [ ] **AC-21 — Pro inventory.** Run `atmos list instances --upload` against a
  recording Pro client in a mixed-format project. Compare the request with an
  independently authored baseline containing built-in and custom instances, a
  disabled instance and an abstract base. Verify identity, effective Pro settings,
  exclusion of abstract instances and the upload field allowlist. Libraries and
  factories contribute only the instances they declare. A declaration failure
  must prevent a partial upload. A local custom-kind fixture already demonstrated
  a gap: stack plan found `script/prod/app` while list instances returned an empty
  list. Exercise registration on both paths. [Inventory upload](../../pkg/list/list_instances.go)

## Inline computed configuration

The [Starlark YAML values PRD](starlark-yaml-values.md) defines `!starlark`
expressions within existing YAML stack manifests. These evaluate typed values
against the merged component context; native Starlark stack definitions remain
a separate design.

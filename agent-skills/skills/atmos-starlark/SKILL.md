---
name: atmos-starlark
description: "Write or review Atmos Starlark (.star) scripts, custom command modules, local service examples, tests, workflow and hook steps, and standalone CLI tools. Choose native Atmos steps, organize reusable modules, replace shell glue, and verify lifecycle, concurrency, and recording behavior. Covers cli.command, stack.new, components.get, parallel tasks, toolchain dependencies, and retries. Use atmos-steps for the YAML catalog and atmos-custom-commands for command declarations."
metadata:
  copyright: Copyright Cloud Posse, LLC 2026
  version: "1.2.0"
  category: ci-automation
---

# Atmos Automation Language

Atmos Automation Language embeds Python-like Starlark in Atmos, with no Python or
Bash installation. Scripts call Atmos directly, sharing its stacks, components,
identities, and toolchain.

Use it for tasks that need Atmos capabilities:

- Deploy components and run any Atmos command: `atmos.terraform("deploy", "vpc", "dev")`,
  or `atmos.container("build", "web", flags={"stack": "dev"})` (then `"push"`) to build and
  push container images.
- Read resolved stack configuration: `components.get("vpc", "dev", "terraform").vars`.
- Pin tools without a manual install: `dependencies.tools("jqlang/jq", "1.7.1")`.
- Use identities and credentials configured under `auth` in `atmos.yaml`; the scripts
  inherit them like any other Atmos command.
- Fan out work safely with `steps.parallel`, retries, and per-task timeouts.

## Choose the smallest native operation

Read the nearest working example and trace the command from a clean checkout before adding a dependency.
For a multi-command example, local services, or a recording, start with
[Design and test an example](references/example-design.md). It includes a runnable test group,
module layout, recovery checks, and a review checklist.

| Need | Start with |
|---|---|
| Run a fixed Atmos command | YAML `type: atmos` with `command: validate stacks`. Omit the leading `atmos`. |
| Combine Atmos calls with branching or data checks | `atmos.<command>(...)` or `atmos.run(["validate", "stacks"])` inside Starlark. |
| Check a URL or call an API | `type: http` or `steps.http(...)` with an explicit expectation and timeout. |
| Write an example test, even a single check | `type: test` with named children, or `steps.test(...)` for a dynamic group. |
| Start and stop local services | Declare container and emulator components in a stack. Use their Atmos lifecycle commands. |
| Run an external tool | Check the native step catalog first. If needed, use `exec.run` with an argument list. |

Keep command declarations in YAML. For inline logic use `type: script` with `interpreter: starlark`.
For a complete entry script use `source: scripts/check.star` on a script step. Atmos infers
Starlark from the extension. For several commands sharing behavior, call functions in one module.

Documentation: [Language reference](https://atmos.tools/automation/language),
[Custom CLI apps](https://atmos.tools/automation/standalone-cli-apps),
[function reference](references/api-reference.md), and the
[script step](https://atmos.tools/steps/type/script).

## Choose the entry point

| Entry point | Run with | Inputs the script reads |
|---|---|---|
| Standalone script | `atmos ./deploy.star args...`, `atmos deploy.star`, or `./deploy` with an Atmos shebang | `cli.command` callback `args` and `flags` dicts; raw `ctx.args`. `ctx.flags`, `ctx.arguments`, and `env` are empty. |
| Custom command step | `atmos <name>` (command declared in `atmos.yaml`) | `ctx.flags` (string, bool, and `int` types preserved), `ctx.arguments` (an omitted optional argument is `""`). `ctx.args` is empty; arguments after `--` are not exposed to scripts. |
| Workflow step | `atmos workflow <name>` | `ctx.flags` (string map). `env` holds only the step's declared `env`. |
| Hook step | lifecycle event (`kind: step`, `kind: steps`, `type: test`) | `ctx.component`, `ctx.hook`, `ctx.operation`. |
| Git hook step | `git.hooks.<name>.steps` run by the installed Git shim | `ctx.args` holds the hook's arguments from Git, such as the commit message path for `commit-msg`. Shell steps get `"$@"` and `ATMOS_GIT_HOOK_ARGS`; `ATMOS_GIT_HOOK_STDIN` is a temp-file path for hooks that receive stdin. |

Details for each entry point:

- Standalone scripts and `cli.command`: [references/standalone-scripts.md](references/standalone-scripts.md).
- Script steps in YAML (templating, output, labels, timeouts, includes): [references/script-steps.md](references/script-steps.md).
- Every predeclared module and function: [references/api-reference.md](references/api-reference.md).

## Minimal examples

Standalone tool with typed inputs:

```python
#!/usr/bin/env atmos

def main(args, flags):
    dependencies.tools("jqlang/jq", "1.7.1")
    for stack in flags["stack"]:
        atmos.terraform("deploy", args["component"], stack)
        ui.success("deployed " + args["component"] + " to " + stack)

cli.command(
    run = main,
    description = "Deploy a component to one or more stacks",
    args = [cli.arg("component", description="Component name")],
    flags = [cli.flag("stack", type="string_list", shorthand="s", required=True)],
)
```

Run it with `./deploy.star vpc --stack=dev --stack=prod`.

Smoke test for a service with a known URL

```yaml
workflows:
  smoke:
    steps:
      - name: api
        type: test
        steps:
          - name: health
            type: http
            url: http://127.0.0.1:8080/health
            timeout: 3s
            expect:
              status: [200]
```

## Language rules

- Dialect: top-level `if`/`for`/`while`, `set()`, and recursion are allowed. A recursion
  depth limit (10,000 frames) stops runaway recursion with a clean "recursion depth
  exceeded" error and a collapsed traceback.
- Globals are assigned once: `x = 1` then `x = 2`, `n += 1` at the top level, or assigning
  `output` in both branches of an if/else fails with `cannot reassign global`. Use
  `output = a if cond else b`, or `def main(): ... return v` then `output = main()`.
  Mutate a dict (`state["n"] += 1`) before `steps.parallel`, which freezes shared state.
- `env`: immutable explicit step inputs (the step's declared `env`). The ambient process
  environment is not copied into it. Child processes from `exec.run` and `atmos.*` still
  inherit the effective process environment; read it with `os.getenv(name, default=None)`
  and pass `env={...}` to add per-call overrides. Missing variables return the default; empty values stay empty.
- `os.platform` and `os.arch` are read-only executable platform/architecture strings. `os.getcwd()` reads
  the script directory; `os.environ()` returns a frozen environment snapshot. `os.setenv(name, value)` and
  `os.chdir(path)` change invocation-local defaults only from the main thread. Parallel tasks inherit those
  defaults and use per-call overrides; host process state stays unchanged.
- `ctx.flags` and `ctx.arguments`: immutable parsed command inputs, preserving host types
  in custom commands. Read these directly; do not map flags through `env` or template
  values into script source.
- Atmos renders step script bodies as Go templates before Starlark runs. Valid `{{ ... }}` actions
  are rendered; malformed or unresolved actions can fail. Write `script: !literal |` when braces
  must remain literal. A script loaded with `!include.raw` is also used as written; one loaded with `!include` is still rendered (move
  the braces into a `load()`ed module, or use `!include.raw`). `!literal` also works on `command`, `interpreter`,
  `working_directory`, `timeout`, and single `env` values; on any other step field it fails config load.
- Output channels: `print` writes data to stdout. `ui.info` (`▶`), `ui.success` (`✓`), and
  `ui.warning` (`⚠`) write Markdown-formatted human status to stderr. Emphasis, code, links, and
  lists are interpreted even without color: ordered lists retain numbering, bullets render as `•`,
  and bare emails/URLs render once. Explicit Markdown links retain their destination.
  Escape Markdown punctuation for literal markers:
  `ui.info("1\\. literal")` prints `▶ 1. literal` (two Starlark backslashes pass one to Markdown).
  `log.trace/debug/info/warn/error(message, **fields)`
  writes diagnostics through the Atmos logger with `step` (and, in parallel tasks, `task`)
  fields; it honors `ATMOS_LOGS_LEVEL`, `--logs-level`, and `logs.file`, and masks secrets.
  `ci.summary`, `ci.comment`, `ci.annotate`, `ci.output`, `ci.env`, `ci.path`, `ci.mask`,
  `ci.check`, `ci.group`, and `ci.sarif` report into the CI provider running the script and
  render locally on stderr when none is detected; `ci.context` describes the run. In CI they
  honor the `ci.*.enabled` switches and warn (naming the flag) instead of failing when one is
  off. Use `ci.*`, never `exec.run(["gh", ...])` or hand-written `$GITHUB_ENV` appends; see
  [references/api-reference.md](references/api-reference.md#ci).
- Top-level `output`: a string is emitted raw, any other value is JSON-encoded, and a value
  that cannot be encoded (such as a function) fails the script. Without `output`, captured
  stdout is the step value.
- `steps.run(type, **fields)` and named handlers such as `steps.http` execute registered
  steps immediately. Read the [step library](references/api-reference.md#step-library)
  and [data helpers](references/api-reference.md#data-helpers) before adding a wrapper.
  Use `fs.digest(path)` for large files, `fs.lock` for cooperating local processes,
  `defer` for scoped cleanup, and `errors.build(...).fail()` for actionable failures.
- `yaml.decode` reads one YAML document. `yaml.validate` checks syntax across documents
  without evaluating tags. Use resolved component configuration for real stack inputs.
  Do not invent `components.list`, `commands.run`, or direct secret, store, or state builtins.
  See [Git sandbox](references/api-reference.md#git-sandbox) for isolated Git checkouts.
- Starlark-specific failures include the traceback; unhandled script errors propagate to
  Atmos's configured error reporting.

## Computed stacks in standalone scripts

Declare a stack at module scope and run its lifecycle methods inside the selected
`cli.command` callback. This example imports the project's API catalog and plans
only the API component:

```python
prod = stack.new("prod", config = {"import": ["catalog/api"]}, vars = {"replicas": 3})

def main(args, flags):
    return prod.plan(flags = {"component": "api"})

cli.command(run = main)
```

The handle exposes `plan`, `test`, `deploy`, and `destroy`. It supplies its own
stack selector. The equivalent named call is
`atmos.stack("plan", flags = {"stack": "prod", "component": "api"})`.
Use `atmos.describe("component", "api", flags = {"stack": "prod"}).data` to inspect
what the plan will use. See [computed stacks](references/api-reference.md#computed-stacks)
for supported inventory reads, selectors, and execution scope.

## Calling Atmos from a script

- `atmos.<command>(...)` exists for every registered Atmos command, including custom
  commands and aliases. Run `print(dir(atmos))` to list them. Positional arguments are
  literal CLI arguments; keyword-only options are `flags`, `args`, `working_directory`,
  `env`, `output`, `check`, and `stdin`. `output` is `"stream"` (default), `"capture"`, or `"viewport"` (falls back to streaming
  without a TTY or in parallel tasks); `exec.run` and `component.exec` take the same modes. A failed `check=True` call
  that reaches the top of the script exits Atmos with the child's exit code. `--profile` and `--identity` reach nested
  `atmos.*` calls in every script context. Example: `atmos.describe("component", "api", flags={"stack": "dev"})`.
- Names that are not valid identifiers (hyphenated command names) are called through
  `atmos.run(["my-command", "arg"])`.
- `atmos.terraform(command, component, stack, flags=, args=, working_directory=, env=, output=, check=, stdin=None)`
  and `atmos.helm(...)` take structured component arguments; `atmos.tf` is `atmos.terraform` with the same signature
  (keyword `component=`, `stack=`, `detailed-exitcode` tolerance). For a reviewed plan, use
  `apply` with the verified `planfile`. Never silently replan.
- Wrappers run the current Atmos binary as a subprocess and return a process result
  (`.stdout`, `.stderr`, `.exit_code`, and `.data`, the lazily decoded JSON of stdout).
  The `atmos.list`, `atmos.describe`, `atmos.config("get")`, `atmos.stack("get")`, and
  `atmos.stack("config", "get")` wrappers default to JSON and captured output, so read `.data`
  directly. For other wrappers, pass `--format=json` flags and read `.data` or
  `json.decode(result.stdout)`.
- The initial default working directory is the directory Atmos was invoked from. `os.chdir` changes
  that default for subsequent Atmos calls; relative per-call directories resolve against the current default.

## Hook context

Component lifecycle hooks expose `ctx.component`, `ctx.hook`, and `ctx.operation`.
Aggregate or unbound hooks have `ctx.component == None`: guard it before reading
`ctx.component.settings` or calling `ctx.component.exec` in shared handlers. Component
settings are read-only; `exec` runs in the component directory. Outside hooks,
`ctx.hook` and `ctx.operation` are `None`; guard them in scripts shared with other callers.
For examples, event outcomes, environment precedence, recursion limits, and stdout
precautions, read [Hook context](references/hook-context.md).

## Parallel functions

Use `steps.parallel` with named `steps.task` calls for concurrent work. Pass functions,
not their evaluated results; return branch-local values instead of mutating shared state.
See [parallel functions](references/parallel-functions.md) for the complete example,
retry and timeout rules, cancellation, and output behavior.

## Toolchain dependencies

Declare tools the script needs with `dependencies.tools(name, version)`:

```python
#!/usr/bin/env atmos
dependencies.tools("jqlang/jq", "1.7.1")
exec.run(["jq", "--version"])
```

The dependency installer installs missing tools and scopes `PATH` to this invocation.
Declare dependencies in the main thread before parallel tasks; branch declarations are
rejected. Identical pins are cached; conflicting versions fail.
`atmos.toolchain("install", "jqlang/jq@1.7.1")` pins the tool in `.tool-versions`.
Subsequent commands honor `toolchain.install`. It returns a process result without
changing the script's `PATH`; use `dependencies.tools` for a script-scoped pin on `PATH`.
Spell tools `owner/name`; ambiguous short names fail. There is no
`atmos.toolchain.install` nested API. See `atmos-toolchain` for registries.

## Process input and file output

Use [Processes](references/processes.md) for `exec.run`, `component.exec`, pipelines, file
redirection, and retry options. Pass sensitive inputs through `stdin=` when supported.
Check failure output too. A child can echo its input. Use `exec.which` to check for an
external binary and `exec.pipeline` for pipes without an intermediate shell.

A background process belongs to its script or task. Use `ready=` with a bounded
`wait_ready(timeout=...)` and expect cleanup on exit. A service that must survive
the command needs its own lifecycle owner.

## Files, modules, and testing

Prefer `kube = module.load("lib/kube.star")` followed by `kube.get("pods")` for shared libraries.
The file defines `def get(...): ...` directly; no export object or repeated function list is needed.
Public globals are exported automatically; names starting with `_` remain private. The namespace and all
library globals are frozen after initialization. `module.load(path)` accepts computed paths and works
inside functions and parallel tasks. Relative paths resolve beside the calling file, or against
`working_directory` for inline scripts. Successful loads share a per-run cache with ordinary `load()`;
concurrent callers initialize a file once, and cycles fail. Ordinary `load()` imports are file-local;
assign one to a global to re-export it.

Use `struct(name="api", port=8080)` for ad hoc records with dot access. Fields cannot be reassigned;
nested collections remain mutable until frozen. Both APIs are automation-only, not YAML `!starlark`
or policy APIs. `module` is a namespace with `.load`, not a callable constructor.

Use `config.load("app.yaml", schema={"host": str, "port": schema.field(int, default=5432)})`
for typed YAML/JSON with dot access, or pass a JSON Schema file or HTTPS URL as `schema=`.
`config.validate(value, schema=...)` checks data already in memory, and `config1.merge(config2)`
deep-merges records with right-hand precedence. Results are frozen. Field rules, defaults, error
positions, and `list_merge_strategy` are in the "Typed configuration" section of
[references/api-reference.md](references/api-reference.md).

For discovery, relative paths, and templating of included files see
[script step paths](references/script-steps.md#files-and-paths).

Use the `atmos-tests` skill for YAML test groups. Check both success and a deliberate
failure with a local fixture. Test retries below the function boundary so they exercise
real policy logic. Keep deployments and state-changing tests opt-in.

For Kubernetes absence checks, use a checked `kubectl get --ignore-not-found -o json`
and assert empty stdout. Do not treat every nonzero exit as absence. For expected
Helm failures, use `check=False`, require a nonzero code, and check the specific
lifecycle diagnostic.

## Terminal recordings

Share the scenario and assertions in one cast module. Expose generation and validation
separately so checking a committed cast cannot replay side effects. Use `cast.recorder(...)`
and `rec.terminal` for the steps, `rec.generate()` to execute them and `rec.validate()`
for saved evidence. See `atmos-cast` and [recording checks](references/example-design.md#record-the-tested-flow).

## Related skills

- `atmos-steps` for the YAML step catalog and shared step fields.
- `atmos-custom-commands` for YAML command declarations, `arguments`, and `flags`.
- `atmos-workflows` and `atmos-hooks` for where script steps run.
- `atmos-container`, `atmos-terraform`, `atmos-toolchain`, `atmos-auth` for the
  capabilities scripts call into.

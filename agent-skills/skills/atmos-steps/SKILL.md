---
name: atmos-steps
description: "Shared Atmos step DSL for workflows, custom commands, hooks, and cast recordings: step types, env, output, working_directory, retry, and native alternatives to shell glue"
metadata:
  copyright: Copyright Cloud Posse, LLC 2026
  version: "1.1.0"
  category: ci-automation
---

# Atmos Steps

Atmos steps are the shared execution DSL used by workflows, custom commands,
hooks (`kind: step`), and cast recordings. When a task involves `steps:`, step
`type`, `working_directory`, `env`, `output`, retries, or hook `with:` payloads,
use this skill together with the surface-specific skill (`atmos-workflows`,
`atmos-custom-commands`, or `atmos-hooks`).

For `interpreter: starlark`, also load `atmos-starlark` for the embedded API,
parallel functions, immutable inputs, and module loading.

## Core Model

A step is a typed action with native fields. Do not treat steps as a place to
write shell scripts by default. Prefer the Atmos field that expresses the
operation directly:

- Use `working_directory` instead of `cd` for real execution. A `type: simulate` child of a
  `mode: steps` cast may display `cd <directory>` to narrate a directory transition, but it
  never changes the working directory of later real steps.
- Use `env` maps instead of inline `FOO=bar command` or `export`.
- Use `output: none` instead of redirecting to `/dev/null`.
- Use `type: script` instead of heredoc shell snippets like `python3 - <<'PY'`.
- Use `type: workdir` with `source` and `reset` instead of `mkdir`, `rm -rf`,
  and `cp`.
- Use `type: atmos` for Atmos commands instead of shelling out to `atmos ...`
  when the surface supports typed steps.
- Group example checks under `type: test` with named cases. Use `type: http`
  for readiness and API assertions. Set a timeout, expected status and, when
  useful, an expected response. Use `steps.http` for dynamic requests in
  Starlark. Keep retries bounded and safe to repeat.
- Use Atmos Terraform/OpenTofu `rc` configuration instead of hand-managing
  temporary `.terraformrc` or `.tofurc` files.

Shell is still valid for real shell work, but it should be a conscious fallback
when no native step type or field expresses the intent.

## Where Steps Run

Step fields are shared, but defaults differ by surface:

- Workflows default command steps to `type: atmos`.
- Custom command string steps historically behave like shell commands; use
  structured step objects when you need typed behavior.
- Hooks use an envelope plus `with:`. For `kind: step`, the hook's `type`
  selects the step type, while `with:` contains the step-specific fields.
- Cast steps can run nested steps and record their terminal output.

Always load the surface-specific skill for invocation rules, path anchoring, and
template context.

## Common Fields

Most typed steps can use these fields when the step type supports them:

```yaml
steps:
  - name: validate
    type: script
    interpreter: python3
    working_directory: !repo-root .
    env:
      ATMOS_LOGS_LEVEL: warn
    output: none
    retry:
      max_attempts: 3
      initial_delay: 2s
    script: |
      print("ok")
```

Important shared fields:

- `name`: Stable step id for logs, dependencies, outputs, and resume behavior.
- `type`: Registered step handler; the canonical catalog below is the source for authored YAML.
- `command`: Command text for command-running steps.
- `script`, `source`, and `interpreter`: Inline script body, or a local script file path (`source`, mutually exclusive with `script`), and the runtime for `type: script`. With `source`, `interpreter` is inferred from the extension (`.star` is `starlark`, `.py` is `python3`, `.sh` is `sh`, `.bash` is `bash`); an explicit `interpreter` wins.
- `working_directory`: Directory for the subprocess or script.
- `env`: Map of environment variables layered onto the step.
- `output`: Output mode: `raw`, `log`, `viewport`, or `none`; `test` groups instead use `failures` or `all`.
- `retry`: Retry policy around the whole step. `retry.conditions` (regexes, optionally `/like this/`, matched against stdout, stderr, and error text) is honored by every step type except `http`; a non-matching failure ends the loop at once, an invalid pattern errors before the step runs, and exit/abort/cancel are never retried.
- `identity`: Atmos identity used when the step runs. Hook steps honor it too; a hook step without `identity` inherits the component's identity when that identity already has valid cached credentials (Atmos never authenticates just to inherit), and a step `identity` overrides it.
- `artifacts`: Expected outputs: `paths` (file globs) and `images` (container image references). Each image is checked against its registry before the step runs; a missing image reruns the step, and with `images` and no `inputs`, existence alone decides. Only a definite not-found counts as missing; auth or network errors fail the step. Templates in `images` render in every step context. Use immutable tags such as a commit SHA: a step that declares only `images` is skipped whenever any image carries a moving tag such as `latest`. Declaring `images` implies `when: checksum.changed`; a step with its own `when` replaces that, so use `when: ci && checksum.changed` to keep the registry check (a bare `when: ci` rebuilds even when the image exists). A build that declares `images` but does not publish runs every time and warns. In `inputs.sources`, a pattern matches files and a bare directory such as `deployment` means every file beneath it.
- `when`: Declarative condition for whether the step runs.
- `needs`: Dependency names for concurrent control steps.
- `expect`: Success criteria beyond a clean exit. `type: shell` accepts `expect: {stdout: [...], stderr: [...], output: [...]}` (regexes, optionally `/.../`, multiline; every list set needs one match; `output` is stdout then stderr), checked after exit 0 on masked output; `tty`/`interactive` shell steps cannot use it. `http` steps use `expect.status` and `expect.response` instead. A mismatch fails the step and is retried only when the step sets `retry:`, whatever `retry.conditions` say. Poll with `expect` plus `retry`, for example `command: aws rds describe-db-instances ... --output text`, `expect: {output: ["/^available$/"]}`, `retry: {max_elapsed_time: 20m, initial_delay: 15s}`.
- `background` and `ready`: `type: shell` steps accept `background: true` (as `type: container` with `action: run` does) to start a long-running command and continue. `ready` is a regex string (matched against stdout then stderr, multiline) or a mapping of `stdout`/`stderr`/`output` to a pattern or list. On a background shell step `timeout` bounds only the wait for readiness (default 90s, requires `ready`) and never kills the process. Atmos holds the next foreground step until the process is ready; `wait`, `wait-all`, and `cancel` target it by `name`, and Atmos stops it when the workflow ends. Not allowed on a background shell step: `retry`, `expect`, `output: viewport`, step `container:`, `tty`, `interactive`; `ready` only on top-level background shell steps. Example: `command: kubectl port-forward svc/api 8080:80`, `background: true`, `ready: "^Forwarding from"`, `timeout: 30s`.
- `timeout`: Duration limit for supported steps. Every overrun reads `step timed out` (`Step '<name>' (type <t>) did not finish within its timeout of <d>`). `sleep` and `http` give `timeout:` their own meaning (duration, per-request limit).
- `tty` and `interactive`: Terminal handoff for commands that need it.

## Step Types

Use [atmos.tools/steps/type](https://atmos.tools/steps/type) and its
type-specific subpages (e.g. `atmos.tools/steps/type/shell`) as the canonical
reference. Current canonical step types include:

- Command and integration: `atmos`, `shell`, `script`, `exec`, `container`,
  `emulator`, `http`, `archive`, `artifact`, `require`, `workdir`, `cast`, `store`.
- Orchestration: `test`, `parallel`, `matrix`, `wait`, `wait-all`, `cancel`.
- Interactive: `input`, `confirm`, `choose`, `filter`, `file`, `write`.
- UI and output: `toast`, `markdown`, `spin`, `table`, `pager`, `format`,
  `join`, `style`, `log`, `junit`, `hint`, `alert`, `say`, `title`, `clear`,
  `linebreak`, `stage`, `sleep`, `env`, `exit`.

For `http` downloads, set `response_file` (streams to disk, replaced only on
success) and `checksum: sha256:<hex>`; an in-memory body over 4 MiB fails.
Set `check: false` to return an unexpected status, or `status_code: 0` with
`metadata.error` for an unreachable endpoint, instead of failing the step.

Use `webhook` only as the `http` alias and `assert` only as the `require` alias;
document and configure the canonical names unless compatibility requires an alias.

If code and docs disagree, inspect the registered step handlers under
`pkg/runner/step/` and schema constants in `pkg/schema/task.go`.

For smoke tests and integration checks, use [atmos-tests](../atmos-tests/SKILL.md)
for test groups, assertions, parallel dependencies, and matrix cases.

## Environment

Prefer map syntax:

```yaml
env:
  PATH: '{{ env "PWD" }}/../../.context/bin:{{ env "PATH" }}'
  ATMOS_LOGS_LEVEL: warn
```

For custom commands, command-level `env` supports the same map style. Use
template expressions such as `{{ env "PATH" }}` or `.Env` where supported. Use
`valueCommand` only when the value genuinely must come from a command's stdout;
do not move shell string building into `valueCommand`.

## Working Directory

Use `working_directory` at the narrowest useful scope:

```yaml
steps:
  - name: docs
    type: shell
    working_directory: !repo-root .
    command: npm run docs:build
```

Do not use `--chdir` or `cd` for real workflow, custom-command, or step execution when
`working_directory` can express the same thing. In a `mode: steps` cast, a display-only
`type: simulate` `cd <directory>` is the exception: use it to keep the recorded story coherent,
and still configure `working_directory` on every real step. Relative paths must be checked
against the surface's base path rules.

Working-directory resolution is not one rule — it differs by surface, and getting this wrong
silently anchors relative fields (`source`, `destination`, `path`, `files`, `context`, ...) to the
wrong directory instead of erroring:

| Surface | Relative `working_directory` resolves against |
|---|---|
| Custom command's own `working_directory:` (command- or step-level) | Atmos `base_path` — always, whether or not the value starts with `./` |
| A workflow's own `working_directory:` (the workflow-level default), or a `type: shell`/`exec`/`atmos` step's `working_directory:` | Atmos `base_path` — always, whether or not the value starts with `./` |
| An extended/registered step type (`archive`, `file`, `junit`, `workdir`, `container`, ...) with its own step-level `working_directory:` | The current working directory — always, whether or not the value starts with `./` |
| `kind: step`/`kind: steps` hook | The component's own working directory for a bare value or when unset; the current working directory for a dot-prefixed value (`.`, `..`, `./x`, `../x`) — see `atmos-hooks` for the full Dot/Bare rule |

A workflow-level `working_directory:` default still reaches extended step types that leave their
own `working_directory:` unset — it falls back to the same `base_path`-anchored resolution the
workflow-level default already gets for shell/exec/atmos steps.

After `working_directory` is resolved, relative handler fields such as `source`, `destination`,
`path`, `files`, and `context` resolve against that directory. For container builds, `Dockerfile`
resolves relative to the resolved `context`, not directly to `working_directory`.

## Output

Use output modes instead of pipe redirection:

```yaml
steps:
  - name: prepare
    type: atmos
    command: terraform generate varfile vpc -s dev
    output: none
```

`output: none` is for quiet setup. `raw` preserves command output, `log` routes
through Atmos logging, and `viewport` is for richer terminal display.

## Script Steps

Use `type: script` for inline scripts:

```yaml
steps:
  - name: validate-cast
    type: script
    interpreter: python3
    script: |
      from pathlib import Path

      text = Path("path/to/your.cast").read_text()
      if "All proofs passed" not in text:
          raise SystemExit("cast validation failed")
```

Do not put `command` on a `script` step. The schema requires `interpreter` and
`script`, or `source` (a local script file) in place of `script`. Atmos infers `interpreter`
from the `source` extension when it is omitted, reads the file when the step runs, and uses it
as written, without rendering it as a template. Remote sources are not supported.

With `interpreter: starlark`, the script runs inside Atmos (no external interpreter) and
can call Atmos commands directly. Load `atmos-starlark` for the API. Step-specific rules:

- Atmos renders valid `{{ ... }}` template actions in the `script` body (inline or `!include`d)
  before running it. Malformed or unresolved actions can fail; a lone `}}` is ordinary text.
  Read inputs from `ctx.flags`, `ctx.arguments`, and `env` instead of templating values into source.
  Use `script: !literal |` or `!include.raw` to run the body as written;
  `!literal` also works on `command`, `interpreter`, `working_directory`, `timeout`, and single `env` values, and
  fails config load on any other step field.
- Script steps default to raw output with no `[step]` or `completed` labels, like shell
  steps. Set `show: {labels: true}` to restore labels. Valid `output:` modes are `raw`,
  `log`, `viewport`, and `none`; `capture` and `stream` are not modes (the error points to `exec.run`, whose
  `output` is `stream|capture|viewport`, as for `component.exec` and `atmos.*`).
- `timeout:` on a script, shell, or atmos step is enforced: the step is canceled and fails with
  `step timed out`. To time an individual task, run
  `steps.parallel(tasks=[steps.task(name="work", function=work, timeout="30s")])`. The timeout covers
  `work`, not the surrounding script.
- `steps.<type>(...)` in a script accepts the common fields (`name, type, output, show, env, working_directory,
  timeout, retry, outputs, with`) plus the type's own; others fail with `unknown field "x" for step type "t"; valid fields: ...`.
- Shell and atmos steps (and every shell-runner caller: custom commands, workflows, `!exec`, hook commands) end the
  whole process tree on timeout or cancel; a child on a terminal stdin stays in the foreground group and only it is
  signalled; Windows kills only the direct child. Shell steps print no "Total for this invocation" metrics line.
- `type: env` / `steps.env` changes reach later child processes and templates, not the Starlark `env` global.
- Git hook shell steps get hook arguments as `"$@"` and `ATMOS_GIT_HOOK_ARGS`; hooks that receive stdin also set
  `ATMOS_GIT_HOOK_STDIN` (temp-file path) and the first shell step reads the data on stdin. A prompt step without
  `default:` fails in a non-TTY hook with a hint to set `default:`.
- Only the values declared under a step's `env:` are rendered as templates. The ambient process
  environment reaches the step's processes verbatim.
- An enabled `container` fails validation for embedded Starlark; set `container: false`.

## Workdir Steps

Use `type: workdir` for repeatable scratch directories:

```yaml
steps:
  - name: stage-fixtures
    type: workdir
    path: .context/casts/demo
    source: demo/casts/fixtures
    reset: true
```

This replaces shell sequences that create, delete, and copy directories.

## Hooks

For hooks, the hook envelope controls lifecycle behavior and `with:` is the
step payload. A scaffold template may use this bridge too, but only with
`kind: step` or `kind: steps` and its two generation events:

```yaml
hooks:
  notify:
    kind: step
    type: http
    events: [after.terraform.apply]
    on_failure: warn
    retry:
      max_attempts: 3
    with:
      url: https://example.com/hook
      method: POST
```

Use `atmos-hooks` for hook events, outcome conditions, `on_failure`, and
preflight behavior.

## Verification

When changing step YAML, verify the user-facing command from the directory where
users actually run Atmos. Prefer `working_directory` fields in YAML and command
tool `workdir` settings in tests over shell `cd` or `--chdir`.

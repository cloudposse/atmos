# Atmos Cast Demos

This directory contains deterministic fixtures and workflows for regenerating committed website asciicasts.

Keep every cast focused on an action and its result. Prefer native Atmos getters,
setters, tables, and concise diffs over full configuration dumps. If YAML is needed,
show only a small, clean snippet that explains the action; never show walls of YAML.

Curated casts are written to `website/static/casts` so the website serves them from `/casts/...`.
Each committed cast path mirrors the repo-relative source path, followed by an action-oriented cast name:

```text
website/static/casts/<source-path>/<cast-name>.cast
/casts/<source-path>/<cast-name>.cast
```

The matching custom command uses the same source path segments and cast name:

```text
atmos casts generate <source-path-segments> <cast-name>
atmos casts validate <source-path-segments> <cast-name>
```

For example, the quick start simple list-and-plan recording is generated with
`atmos casts generate examples quick-start-simple list-and-plan` and committed as
`website/static/casts/examples/quick-start-simple/list-and-plan.cast`.
These fixtures are intentionally separate from `examples/` and `tests/fixtures/`.

`atmos.yaml` only defines shared setup. Generate and validate commands live
under the default-imported `atmos.d` tree. Per-cast command files mirror the
cast source path and cast name:

```text
atmos.d/<source-path>/<cast-name>.yaml
```

Aggregate commands live next to the demos they group:

```text
atmos.d/<source-path>/all.yaml
```

For example, `atmos.d/examples/all.yaml` defines `casts generate examples`,
and `atmos.d/demo/fixtures/basic/all.yaml` defines
`casts generate demo fixtures basic`. Do not use numbered filenames for cast
commands; the file path should describe the command group or demo it owns.

Run these commands with the process working directory set to `demo/casts`.

Generated `.cast` files use asciicast v3. For `type: cast` recordings in
`mode: steps`, use top-level `title:` for the human-readable cast label. Reserve
top-level `command:` for recordings that execute one real command or session.
Nested shell steps still use `command:` because those commands are actually run.

Regenerate one cast:

```sh
atmos casts generate examples quick-start-simple list-and-plan
atmos casts generate examples sops-secrets secret-lifecycle
atmos casts generate cli commands cast usage
atmos casts generate cli commands cast play
atmos casts generate cli commands cast render
atmos casts generate cli command-discovery
atmos casts generate demo fixtures native-terraform plan
atmos casts generate demo fixtures starlark release-plan
atmos casts generate demo fixtures demo-vendoring pull
atmos casts generate demo fixtures basic list-stacks
```

Regenerate every committed cast:

```sh
atmos casts generate all
atmos casts generate examples
```

The command provisions demo fixtures into `../../.context/cast-fixtures` before recording so
the generated casts are reproducible without mutating the source examples.

The command discovery cast builds Atmos and prepares its own offline Git source
from Quick Start Simple. Validate it with `atmos casts validate cli command-discovery`.

`casts generate all` is intentionally the slow path. Prefer the per-demo commands
while tuning recordings.

## Homepage recordings

`atmos casts generate demo landing` regenerates the dedicated homepage casts.
Use a trailing name such as `kubernetes` to record just one. These commands build
Atmos with `casts setup landing` and copy only `demo/landing/fixtures/`; they do
not provision the example fixtures used by the broader `casts setup`. See
[the landing demo guide](../landing/README.md).

## Kubernetes operator and stored plans

From a source checkout, build Atmos and put it on `PATH` so the recorded commands and controller use the same revision. Start Docker and install Go, Git, kubectl, the AWS CLI, curl, jq, and OpenSSL. From the repository root:

```sh
mkdir -p .context/bin
go build -o .context/bin/atmos .
export PATH="$PWD/.context/bin:$PATH"
cd demo/casts
atmos casts generate examples kubernetes-operator reviewed-apply
atmos casts validate examples kubernetes-operator reviewed-apply
```

Generation starts disposable K3s, Gitea, and Floci emulators, publishes the example in Gitea, and records the revision plan, S3 artifacts, PR review, merge, applied Kubernetes output, controller log stream and same-revision reconciliation result. Validation checks the saved cast offline. This recording is opt-in because it builds a controller image and starts containers.

## Backstage service catalog

Start `examples/backstage` with `atmos backstage up`, then run from this directory:

```sh
atmos casts generate examples backstage service-catalog
atmos casts validate examples backstage service-catalog
```

This opt-in cast reuses the live demo, runs the native test suite, and creates
and merges one service PR through Gitea Actions. It leaves the portal and service
running for inspection. It is excluded from bulk generation because it uses the
live demo's shared ports and state. Its read-only validator is included in
`casts validate examples`.

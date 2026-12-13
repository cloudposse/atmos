# Fix: Custom command deprecation notices, experimental prompt order, and flag lifecycle conflicts

**Date:** 2026-11-30

## Summary

A field test of the custom command help and lifecycle fields (`long_description`, `examples`,
`experimental`, `deprecated`, flag `internal`/`deprecated`/`env`, Starlark `cli.command`/`cli.flag`/`cli.arg`,
and interactive prompts for missing required inputs) found that deprecation notices were written to
standard output, mixed into a command's data. It also found that a disabled experimental script prompted for
input before refusing to run, and that a few combinations of settings produced confusing errors or no warning
at all. This change routes every deprecation notice through the UI layer and fixes those cases.

## Context

- **Deprecation notices on stdout.** YAML custom commands set Cobra's `Deprecated` field and pflag's
  `MarkDeprecated`. Cobra prints the command notice with `c.Printf`, which writes to the command's output
  stream, and the root command points that stream at standard output. pflag prints the flag notice to its flag
  set's output. Both notices therefore landed in the same stream as the command's data, so
  `atmos <deprecated-command> | jq` received the notice as input. Standalone scripts used plain `ui.Writeln`
  instead of a warning.
- **Prompt before refusal.** The standalone runner prompted for missing required inputs before applying
  `settings.experimental`, so a disabled experimental script asked the user to choose values and only then
  reported `experimental command is disabled`. YAML commands were not affected: Cobra runs the root command's
  experimental check before the command's `PreRun`, where prompting happens.
- **`env` errors named the wrong source.** An `env` value outside a flag's `values:` list failed with
  `invalid value "db" for flag --tier`, naming a flag the user never typed.
- **Deprecated flag set through `env`** printed no notice.
- **Contradictory settings were accepted.** `required` + `deprecated` made every run use the flag that is going
  away, and `required` + `internal` demanded a flag that help never lists. Both failed only with Cobra's generic
  `required flag(s) "x" not set`.
- **AI command list.** `atmos_list_commands` filtered only hidden commands, so deprecated custom commands were
  offered to the AI as normal commands, and experimental commands were not marked.

Running an experimental command as a dependency of another command skips the experimental check. This is
intended (dependency runs stay quiet), so it is now documented instead of changed.

## Changes

- `cmd/custom_command_metadata.go`: a deprecated command is hidden and carries its message in an annotation
  instead of Cobra's `Deprecated`. A deprecated flag is hidden instead of pflag-deprecated.
  `warnDeprecatedCustomInputs` prints `ui.Warningf` notices for the command and for each deprecated flag set on
  the command line or through `env`, naming the variable in the second case. It runs in `PreRun`, so dependency
  runs print it too. `applyCustomFlagEnvironment` validates `env` values against `values:` and reports a
  rejection with an error that names the variable, and returns which flags it set.
- `cmd/standalone_command.go`, `cmd/standalone_command_metadata.go`: the program's deprecation notice and
  `settings.experimental` now run before any prompt. Deprecated flags are hidden and their notices, including
  `env`-sourced ones, are printed with `ui.Warningf` after input is collected. The pflag output redirection is
  removed.
- `pkg/customcommand/flags.go`, `errors/errors_configuration.go`: `ValidateFlag` rejects `required` +
  `deprecated`, and `required` + `internal` without `env`, with the new `ErrCustomCommandFlagConflict`. As
  with other invalid flag settings, the command becomes a stub that reports the error when run, and other
  commands keep working.
- `pkg/script/starlark/stdlib/cli/declarations.go`: `cli.flag` rejects the same two combinations.
- `pkg/ai/tools/atmos/list_commands.go`: command nodes and list entries carry `Experimental` (inherited by
  subcommands), shown as `[EXPERIMENTAL]` in the text output and `experimental` in the data. Deprecated custom
  commands are now hidden, so the existing hidden filter leaves them out.
- Docs: flags page (notice stream, `env` notice, the two conflicting combinations), custom command page
  (deprecation notice stream, dependency runs and experimental status), `cli.flag` page, and the
  `atmos-custom-commands` and `atmos-starlark` skill references.
- Tests: `cmd/custom_command_deprecation_test.go`, `cmd/standalone_command_prompt_test.go` (disabled program
  refuses before prompting), `pkg/customcommand/flags_test.go`, `pkg/script/starlark/stdlib/cli/lifecycle_test.go`,
  and `pkg/ai/tools/atmos/list_commands_experimental_test.go`, plus updated assertions in
  `cmd/custom_command_metadata_test.go`.

Review of the change on PR #3793 found seven more problems, fixed here too:

- `cmd/custom_command_metadata.go`: a flag's `env`, `values`, deprecation message, and owning command are now
  recorded as annotations on the flag itself. A child custom command shares its parent's flag objects, so it
  applies an inherited flag's `env` binding, `values:` check, and deprecation notice. Before, a required parent
  flag failed on the child path even when its variable was set.
- `pkg/taskgraph/adapters/cobra_command.go`: a dependency run stops before `Run` when its `PreRun` recorded a
  failure, such as an unparsable `env` value. Before, the dependency's steps ran with partly populated flags.
- `pkg/script/starlark/errors.go`: when a host refusal and a failing deferred call happen together, the cleanup
  failure stays in the error chain and the message instead of being dropped.
- `cmd/custom_command_prompt.go`: every option list is resolved before the first prompt, so an input with
  nothing to choose from fails before the user answers the others.
- `pkg/script/standalone/input.go`: an explicitly supplied empty argument is checked against its `choices`.
- `cmd/standalone_command_prompt.go`: a chosen `string_list` value containing a comma or quote is encoded as one
  CSV field, so it stays one list element.
- Prompt tests clear the fixtures' `env` variables, so an inherited value cannot skip an expected prompt.

A second review round found two more:

- `cmd/custom_command_prompt.go`, `cmd/custom_command_metadata.go`: a required flag inherited from a parent
  custom command is now prompted for on the child command. Before, the prompt looked only at the child's own
  flags, so a child run without the parent's required flag failed with Cobra's `required flag(s)` error even
  when the flag had `values:` to choose from. The flag's prompt title and value source are now recorded on the
  flag, and a chosen value is set on the flag object itself.
- `pkg/script/starlark/errors.go`: a host refusal is reported as the primary error only when the script body
  raised it. When the body failed and a deferred call then raised a refusal, the body's error is reported as
  before, with the refusal kept in the chain.

A third review round found two problems with commands that dispatch to a `default` subcommand:

- `cmd/cmd_utils.go`: an interactive run of the parent command now prompts for the parent's missing required
  flags before the dispatch. Before, the prompt step returned early on the default path, and Cobra then
  rejected the missing flag. The parent's positional arguments are not prompted for, because the default
  path does not use them.
- `cmd/cmd_utils.go`, `pkg/taskgraph/adapters/cobra_command.go`: the default subcommand runs on its parent's
  context, which is restored afterwards. A parent dispatched as a dependency therefore no longer lets its
  default subcommand show a prompt, and a failure in the subcommand's `PreRun` stops it before `Run` and is
  reported to the dependency's error sink, instead of exiting the process.

A fourth review round found four more problems on the same path:

- `cmd/cmd_utils.go`, `pkg/taskgraph/adapters/cobra_command.go`: a direct dispatch of a default subcommand and a
  dependency dispatch of the same command now take one shared lock per command, so they cannot change the
  command's context at the same time.
- `cmd/cmd_utils.go`: a default subcommand with nothing to run reports its error to the dependency's error sink,
  like other `PreRun` failures, instead of exiting the process.
- `cmd/cmd_utils.go`: the argument check accepts a run without arguments that dispatches to the default
  subcommand, so the parent's flag prompt runs instead of a count error for the parent's required arguments.
- `cmd/cmd_utils.go`, `pkg/taskgraph/adapters/cobra_command.go`: the dependency graph expands only the parent's
  dependencies, so the default subcommand now resolves its own. It still reports into the parent's error sink,
  and it still does not prompt.

A fifth review round found two more problems:

- `pkg/taskgraph/adapters/cobra_command.go`, `cmd/cmd_utils.go`: a default subcommand that depends on its own
  parent no longer deadlocks when the parent runs as a dependency. The dispatch context now records the command
  locks its chain holds. A nested dispatch of a held command takes a lock that only its siblings share, and
  afterwards restores the enclosing run's flags and context. Dispatches from separate chains still wait for
  each other.
- `pkg/script/starlark/host_refusal_test.go`: the error-format assertions strip color codes. CI runners report
  color support, and the formatter then styles each word separately, so `body failed` did not match.

A sixth review round found one more problem:

- `cmd/cmd_utils.go`, `pkg/taskgraph/adapters/cobra_command.go`: a default subcommand that depends on its parent
  without arguments no longer loops. The dispatch context records each default subcommand the chain has run.
  When the parent reaches the same default dispatch again, the command fails with an invalid-configuration
  error. A dependency on the parent with `args` still runs, because it does not dispatch to the default.

A seventh review round found one more problem:

- `pkg/taskgraph/adapters/cobra_command.go`: a dependency on a custom command with an invalid configuration no
  longer panics. The stub that stands in for such a command defines only `RunE`, and dependency dispatch called
  the missing `Run`. Dispatch now calls `RunE` when the command defines it, so the dependent command fails with
  the stored configuration error.

## Validation

- End-to-end with a local build (`go build -o build/atmos .`) against scratch `atmos.yaml` fixtures:
  - `atmos old 2>/dev/null` and `atmos deploy vpc --environment=x 2>/dev/null` print only the commands' own
    output. The notices appear only on standard error, as `⚠ Command "old" is deprecated, …` and
    `⚠ Flag --environment has been deprecated, …`. Before the fix, both notices appeared on standard output.
  - The deprecated command is absent from `atmos --help`.
  - `RD_ENV=dev atmos rdenv` prints `⚠ Flag --environment (set by RD_ENV) has been deprecated, …`.
  - `FT_TIER=db atmos pickenv` reports that `FT_TIER` sets `--tier` to an invalid value and lists the valid values.
  - A `required` + `deprecated` flag makes only that command fail with the conflict error. `atmos --help` and
    other commands still load.
- A temporary test reproduced the prompt-before-refusal order (two prompts, then
  `experimental command is disabled`) before the fix. The permanent test
  `TestStandaloneCommandDisabledExperimentalRefusesBeforePrompting` now asserts no prompts.
- `go test ./cmd/... ./pkg/flags/... ./pkg/script/... ./pkg/config/schema/... ./pkg/schema/... ./pkg/taskgraph/... ./pkg/customcommand/... ./pkg/ai/tools/... ./errors/... -count=1`:
  96 packages passed.
- `atmos lint --changed`: 0 issues.
- `cd website && npm run build`: succeeded. It reports the same 141 broken anchors as before this change, on
  pages this change does not touch.
- Review fixes: regression tests for each item, plus an end-to-end run where `DEPLOY_STACK=dev atmos deploy app`
  satisfies the parent's required `--stack` on the child path and `DEPLOY_STACK=` still reports it missing. The
  prompt tests pass with `DEPLOY_REGION=east PR_ENV=prod` set in the environment.
- Second review round: `TestCustomCommandPromptsForInheritedRequiredFlag` and
  `TestScriptErrorKeepsBodyErrorWhenCleanupRefuses`.
- Third review round: `TestCustomCommandPromptsForParentFlagsBeforeDefaultDispatch`,
  `TestDefaultSubcommandKeepsDependencyContext`, and `TestDependencyError`.
- Fourth review round: `TestDefaultPathSkipsRequiredArgumentCount`,
  `TestDefaultSubcommandResolvesItsOwnDependencies`, `TestEmptyDefaultSubcommandReportsToDependencySink`,
  `TestDefaultSubcommandWaitsForDirectDispatch`, and `TestInDependencyRunAndWithOwnDependencies`, with `-race`.
- Fifth review round: `TestCustomCommandRunner_NestedDispatchOfHeldCommand` and
  `TestLockCommandContext_SeparateChainsSerialize` with `-race`, and the `TestScriptError` tests with
  `ATMOS_FORCE_COLOR=true`.
- Sixth review round: `TestRepeatedDefaultDispatchReportsCycle` with `-race`, and an end-to-end run with a local
  build. `atmos p`, where `p` defaults to `s` and `s` depends on `p`, exits with code 1 and the cycle error,
  also when run as a dependency of another command. `atmos q`, where the default subcommand depends on
  `q prepare`, prints `q-prepare` and then `t`.
- Seventh review round: `TestCustomCommandRunner_RunEDependencyReturnsItsError` and
  `TestCustomCommandRunner_RunEDependencySucceeds`, and an end-to-end run with a local build. `atmos a`, where `a`
  depends on `b` and `b` declares a flag of type `nonsense`, exits with code 1 and the unsupported flag type
  error.
- Not validated: an interactive picker driven by keyboard in a real terminal. Under `script`, the picker waits for
  a terminal color query reply that `script` never sends, so prompt behavior is covered by tests that drive
  Cobra's lifecycle with a stubbed picker.

## Follow-ups

Found during the same field test, already present on `main`, awaiting a per-item decision on fixing them in this
PR or tracking them separately:

- A child custom command cannot read its parent's flags: `{{ .Flags.region }}` in a child fails with
  `map has no entry for key "region"` even when `--region` is passed, so `env` on a parent flag cannot reach a
  child either.
- A wrongly typed boolean field in `atmos.yaml` (for example `experimental: "yes"`, or the existing `internal:`)
  stops every Atmos command from loading, including `atmos validate schema`, with a decode error that names
  neither the file nor a fix.

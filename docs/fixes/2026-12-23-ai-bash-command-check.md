# Fix: `execute_bash_command` checks every command in the script

**Date:** 2026-12-23

## Summary

The AI tool `execute_bash_command` had three gaps:

- The denylist (`rm`, `dd`, `kill`, ...) was checked against the first word only, while the whole
  string ran through `sh -c`. `true; rm x`, `ls | xargs rm`, `echo $(rm x)`, `/bin/rm x`,
  `A=1 rm x`, `'rm' x`, `sh -c 'rm x'`, and `eval rm x` all ran.
- `working_dir` accepted any absolute path and any `../` path, so commands could run outside the
  Atmos base path.
- The tool was not restricted, so `atmos mcp start` (which defaults to `mode: allow` because it
  cannot prompt) ran shell commands with no Atmos-side approval.

Now the whole command line is parsed and every command in it is checked, `working_dir` must stay
inside the base path, and the tool is restricted.

## Changes

- `pkg/ai/tools/atmos/execute_bash_validate.go`, `execute_bash_wrappers.go`: the command is
  parsed with `mvdan.cc/sh/v3/syntax` (bash dialect). Every simple command is checked: lists,
  pipelines, subshells, groups, command and process substitutions, function bodies, and
  here-documents. The command name is unquoted and reduced to its lower-case base name, so
  `/bin/rm`, `'rm'`, `r\m`, and `RM` match `rm`. Commands started through `sh`/`bash`/... `-c`,
  `eval`, `alias`, `trap`, `find -exec`, and wrappers (`env` including `-S`, `sudo`, `doas`,
  `nohup`, `timeout`, `nice`, `ionice`, `stdbuf`, `setsid`, `command`, `builtin`, `exec`,
  `xargs`, `time`, `busybox`, `chroot`) are checked too; each wrapper skips its own options and
  their values. Also refused: a command name built when the command runs (`$X`, `$(...)`, globs,
  braces), a shell that reads its script from standard input (`... | sh`), `find -delete`, a parse
  error, and more than 8 levels of nested scripts. The dead `rm -rf` argument check and
  `ErrAICommandRmNotAllowed` are removed.
- `pkg/ai/tools/atmos/base_path.go`: `resolveWithinBasePath` follows symlinks on the base and on
  the longest existing part of the target, then checks containment with `filepath.Rel`. The command
  runs in the resolved directory. `read_file` and `edit_file` are unchanged.
- `pkg/ai/tools/atmos/execute_bash.go`: uses both checks; `IsRestricted()` returns `true`.
- `errors/errors_integrations.go`: `ErrAICommandNotLiteral`, `ErrAICommandParseFailed`,
  `ErrAICommandShellStdin`, `ErrAICommandNestedTooDeep`, `ErrAIWorkingDirOutsideBasePath`.
- Docs: `website/docs/cli/configuration/ai/tools.mdx`, `website/docs/ai/mcp-server.mdx`.

## Behavior change

- `atmos mcp start` refuses `execute_bash_command` unless `ai.tools.allowed` lists it. The error
  hint says so. With `allowed` set, only matching tools are offered, so list the others too.
- `atmos ai chat`/`ask`/`exec`: no change. The tool already prompted under the default
  `require_confirmation`, and `mode: allow` still runs it without a prompt (restricted tools only
  need `allowed` where nobody can be asked).
- `RegisterReadOnlyTools` (AI analysis in `atmos aws security`) never offered this tool.

## Validation

- New tests, confirmed failing on `main` and passing with the fix:
  - `TestExecuteBashCommandTool_DeniedCommandLaterInScriptDoesNotRun`: 11 forms; asserts the
    target file in a temp dir survives.
  - `TestExecuteBashCommandTool_WorkingDirOutsideBasePathIsRefused`: absolute, `../`, symlink.
  - `TestExecuteBashCommandTool_Interface`: `IsRestricted()` is `true`.
  - `TestInitializeAIComponents_BashToolNeedsAllowedList` (`cmd/mcp/server`).
- Validation-only table tests (nothing runs): `TestValidateShellCommand_*` (denied forms, names
  built at run time, shell reading standard input, parse error, nesting limit, and common commands
  that must stay allowed such as `ls -la | grep foo`, `git init`, `atmos describe stacks | jq .`,
  `timeout 300 atmos terraform init vpc -s dev`), `TestResolveWithinBasePath*`.
- `go test ./pkg/ai/... ./pkg/mcp/... ./cmd/mcp/... ./cmd/ai/... ./cmd/aws/security/...` passed.
  The website build passed.

## Follow-ups

None.

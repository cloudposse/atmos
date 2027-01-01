# Fix: `execute_bash_command` checks every command in the script

**Date:** 2026-12-23

## Summary

`execute_bash_command` runs its command line with `sh -c`. Its denylist (`rm`, `dd`, `kill`, ...)
now applies to every command in that line, `working_dir` must stay inside the Atmos base path, and
the tool is restricted, so `atmos mcp start` (which cannot prompt) runs it only when it is listed in
`ai.tools.allowed` (except under `mode: yolo`, or the deprecated `yolo_mode: true` when `mode` is not
set).

## Context

The denylist applied to the first word of the command line only. `working_dir` was used as given,
so it could point anywhere. The tool was not restricted, so `atmos mcp start` ran it like any other
tool that needs approval.

## Changes

- `pkg/ai/tools/atmos/execute_bash_validate.go`, `execute_bash_words.go`, `execute_bash_shells.go`,
  `execute_bash_alias.go`, `execute_bash_find.go`, `execute_bash_wrappers.go`,
  `execute_bash_options.go`: the command is parsed with
  `mvdan.cc/sh/v3/syntax` twice, as bash and as POSIX `sh`, because it runs with `sh -c` and `sh` is
  either, and both results are checked. Every simple command is checked: lists,
  pipelines, subshells, groups, command and process substitutions, function bodies, and
  here-documents. The command name is unquoted and reduced to its lower-case base name, so a path,
  quotes, escapes, and case do not change the match. Commands started through `sh`/`bash`/... `-c`,
  `eval`, `alias`, `trap`, `find -exec`, and wrappers (`env` including `-S`, `sudo`, `doas`,
  `nohup`, `timeout`, `nice`, `ionice`, `stdbuf`, `setsid`, `command`, `builtin`, `exec`,
  `xargs`, `time` (also as the bash keyword), `busybox`, `chroot`) are checked too. Each wrapper
  reads its own options from a table: grouped short options, values attached or in the next word,
  and unambiguous long-option prefixes; an unknown option is refused. Every word the check reads
  to find a command (wrapper options, their values and skipped operands, shell options and their
  values, `find` operands, `-exec` arguments, `eval`/`alias`/`trap` arguments) must expand to one
  argument: an unquoted expansion, substitution, glob or brace list, and `"$@"` or `"${a[@]}"`,
  are refused, while a quoted one such as `-name "$X"` is allowed. `env`/`sudo` skip any word with
  `=` before the command (`=x`, and `-a=1` after `--`). `env -` is an option, and an `env -S`
  value must be plain words. `command -v`/`-V` (also grouped, as in
  `-pv`) only looks the command up and is allowed. Under `xargs`, a wrapper or shell must name its
  command or `-c` script, and `find` is refused. The `xargs -I` string, and the `{}` of a
  `find -exec` command, cannot be part of a command name, a script, or a word the check reads to
  find the command; plain data arguments (`wc -l {}`) may contain it. An alias whose value ends in a
  blank or separator, runs a shell, wrapper, `find`, `eval`, `alias`, `trap`, or `time`, or has a
  command with no executable (only assignments or redirections), is refused, because the words used
  after the alias are added to it. Brace lists are found also when nested (`r{m,{m}}`) or split across quoted parts (`r{m,"m"}`); bracket globs are found the same way (`-delet["e"]`), and escaped characters stay literal. Also refused: a command name built when the command runs (`$X`, `$(...)`, globs, braces),
  a shell that reads its script from standard input (`... | sh`, `sh -`), the `find -delete` action
  (not `-delete` as a test operand or inside an `-exec` command), a `find` argument outside a test
  operand that is not written out, a parse error in either dialect, and more than 8 levels of
  nested scripts. The dead `rm -rf` argument check and `ErrAICommandRmNotAllowed` are removed.
- `pkg/ai/tools/atmos/execute_bash_report.go`: errors for a refused command give the reason (the kind of
  expansion, the command that has an unknown option, the line and column of a parse error) without quoting the command,
  because its words can hold values such as tokens. These errors are logged and returned to the AI
  client. The debug log of `execute_bash_command` gives the directory but not the command, and the
  debug log of `atmos ai chat` (`pkg/ai/tui/chat_ai.go`) gives the names of tool parameters but not
  their values.
- `pkg/ai/tools/atmos/base_path.go`: `resolveWithinBasePath` resolves the base and the target one
  component at a time, as the OS does: a symlink is replaced by its target before the `..` after
  it is applied, a symlink whose target does not exist resolves to that target, and loops are
  refused. Containment is then checked with `filepath.Rel`, and the command runs in the resolved
  directory. `read_file` and `edit_file` are unchanged.
- `pkg/ai/tools/atmos/execute_bash.go`: uses both checks; `IsRestricted()` returns `true`. A
  command that did not start reports `exit_code` `-1` instead of `0`.
- `errors/errors_integrations.go`: `ErrAICommandNotLiteral`, `ErrAICommandParseFailed`,
  `ErrAICommandShellStdin`, `ErrAICommandNestedTooDeep`, `ErrAICommandUnknownOption`,
  `ErrAICommandFromInput`, `ErrAICommandSplitStringNotPlain`, `ErrAICommandAliasUnsupported`,
  `ErrAIWorkingDirOutsideBasePath`.
- Docs: `website/docs/cli/configuration/ai/tools.mdx`, `website/docs/ai/mcp-server.mdx`.

Behavior change:

- `atmos mcp start` refuses `execute_bash_command` unless `ai.tools.allowed` lists it, except in
  `mode: yolo` (or the deprecated `yolo_mode: true` when `mode` is not set; an explicit `mode` wins),
  which runs every tool. The error hint says so. With `allowed` set, only matching
  tools are offered, so list the others too. The denylist applies in every mode, `yolo` included.
- `atmos ai chat`/`ask`/`exec`: no change. The tool already prompted under the default
  `require_confirmation`, and `mode: allow` still runs it without a prompt (restricted tools only
  need `allowed` where nobody can be asked).
- `RegisterReadOnlyTools` (AI analysis in `atmos aws security`) never offered this tool.

## Validation

- New tests, confirmed failing on `main` and passing with the fix:
  - `TestExecuteBashCommandTool_DeniedCommandLaterInScriptDoesNotRun`: 11 forms; asserts the
    target file in a temp dir survives.
  - `TestExecuteBashCommandTool_WorkingDirOutsideBasePathIsRefused`: absolute, `../`, symlink.
  - `TestResolveWithinBasePath_DotDotAfterSymlink`, `TestResolveWithinBasePath_DotDotAfterSymlinkToOutside`,
    `TestResolveWithinBasePath_DanglingSymlinks`: `..` after a symlink, dangling symlinks, loops.
  - `TestExecuteBashCommandTool_CommandThatDoesNotStartHasNoExitCodeZero`.
  - `TestValidateShellCommand_QuotedAssignmentsBeforeWrappedCommand`: quoted `NAME=value` words
    before the wrapped command.
  - `TestExecuteBashCommandTool_ScriptReadDifferentlyByPOSIXShellDoesNotRun`: scripts bash and a
    POSIX shell read differently; asserts the target file survives.
  - In `execute_bash_forms_test.go`: `TestValidateShellCommand_ShellLoneDashEndsOptions`,
    `_FindArgumentsMustBeWrittenOut`, `_FindExecWithRunTimeWord`, `_TimeOptions`,
    `_AssignmentWordsThatSplit`, `_EnvDashIsOption`, `_XargsInputCannotSupplyCommand`,
    `_EnvSplitStringMustBePlain`, `_GroupedShortOptions`, `_LongOptionAbbreviations`,
    `_ScriptMustPassBothShellGrammars`.
  - In `execute_bash_split_test.go`: `TestValidateShellCommand_FindOperandsMustBeOneArgument`,
    `_FindExecPlaceholder`, `_FindExecArgumentsMustBeOneArgument`, `_AliasesThatTakeLaterWords`, `_AliasesWithoutExecutable`,
    `_NestedBraceListsInCommandName`, `TestHasBracePattern`, `_BraceListAcrossQuotedParts`, `_GlobAcrossQuotedParts`,
    `_EscapedPatternCharactersStayLiteral`,
    `_EnvAssignmentOperands`, `_XargsPlaceholderInWrapperWords`, `_SkippedValuesMustBeOneArgument`.
  - In `execute_bash_report_test.go`: `TestExecuteBashCommandTool_RefusedCommandTextIsNotReported` (every kind
    of refusal, with the log captured) and `_RunCommandTextIsNotLogged`; in `pkg/ai/tui`:
    `TestChatModel_ExecuteToolCalls_LogsParameterNamesOnly`.
  - `TestExecuteBashCommandTool_Interface`: `IsRestricted()` is `true`.
  - `TestInitializeAIComponents_BashToolNeedsAllowedList` (`cmd/mcp/server`).
- Validation-only table tests (nothing runs): `TestValidateShellCommand_*` (denied forms, names
  built at run time, shell reading standard input, parse error, nesting limit, `find` test operands
  and `-exec` arguments that are not actions, `command -pv` lookups, and common commands
  that must stay allowed such as `ls -la | grep foo`, `git init`, `atmos describe stacks | jq .`,
  `timeout 300 atmos terraform init vpc -s dev`), `TestResolveWithinBasePath*`.
- `go test ./pkg/ai/... ./pkg/mcp/... ./cmd/mcp/... ./cmd/ai/... ./cmd/aws/security/...` passed.
  The website build passed.

## Follow-ups

None.

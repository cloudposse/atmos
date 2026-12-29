# Fix: `atmos ai exec` lets the AI recover from unknown tools and exits 2 on tool errors

**Date:** 2026-12-20

## Summary

`atmos ai exec` had two bugs in how it handles tool errors:

- When the AI called a tool name that is not registered, the run stopped at once with a
  `tool_error`. The AI never saw the error and could not pick a valid tool.
- A `tool_error` was meant to exit with code `2`, but the process exited with `1`.

Now a call to an unknown tool goes back to the AI like any other failed tool call, with the
names of the available tools. A `tool_error` exits with `2`.

## Context

Reported in a review question on #3923: agents often call tools incorrectly and then recover,
so ending the run on a tool error looked wrong.

Every failed tool call already went back to the AI, except one case. #2903 made a call to an
unregistered tool name end the run, on the grounds that the AI "cannot retry around" it. The AI
can retry if it is told which tools exist, which is the usual way agent loops handle this.

The exit code was wrong because `exitWithError` in `cmd/ai/exec.go` returned a private
`execError` type. `errUtils.GetExitCode`, which `main.go` uses for the process exit code, does
not know that type and returned the default `1`. `execError` had no `Unwrap`, so `errors.Is`
could not see the sentinel error it wrapped. The existing tests checked the private field, not
the exit code the process uses.

## Changes

- `pkg/ai/executor/executor.go`: removed the early stop for unregistered tool names. A failed
  call to an unknown tool is recorded with the error
  `AI tool not found: "<name>". Available tools: <sorted names>` and sent back to the AI. The run
  now ends with `tool_error` only when the AI is still calling tools at `max_tool_iterations`.
- `cmd/ai/exec.go`: `exitWithError` attaches the exit code with `errUtils.WithExitCode`, and
  `execError` gains `Unwrap`.
- `website/docs/cli/commands/ai/exec.mdx`, `website/docs/functions/automation/atmos.ai.mdx`: exit
  code `2` means the AI reached the tool-call limit, and a failed tool call does not end the run.
  `success: true` means no execution error was reported, not that every tool call worked or that
  the answer is complete: a provider token-limit stop can return a truncated answer. The CI gate,
  ticket and `atmos.ai` examples now also check `tool_calls` for failed calls and
  `metadata.stop_reason` for `max_tokens`. The CI gates pass only a confirmed success, so empty
  or invalid JSON output also fails them. The help's examples sit in a `bash` code fence, so the
  help renderer keeps each shell line instead of merging the CI gate into one invalid line, and the
  gate's `jq` filter is split across lines to fit the help width. `stop_reason` is set only when the AI can call tools;
  with `--no-tools`, or when no tools are available, the JSON output does not show whether the answer
  was cut off, and the gate examples say so. Exit code `0` is
  described as "the run finished", and the "Error Handling" example and best practice no longer
  treat exit code `0` alone as a passed check: after the exit code, the example applies the same
  JSON gate.
- `cmd/ai/markdown/atmos_ai_exec.md` and its help recording
  `website/static/casts/screengrabs/atmos-ai-exec--help.cast`: the same exit-code text in
  `atmos ai exec --help`. The old text also said an unreachable MCP server stopped the run, which
  was never true: only the tool registry returns "not found".

## Validation

- New tests, each confirmed failing on the code from `main` and passing with the fix:
  - `TestExecutor_ExecuteWithTools_UnknownToolRecovers`: the AI gets the error with the sorted
    tool names and the run succeeds on the next turn.
  - `TestExecutor_ExecuteWithTools_UnknownToolExhaustsIterations`: an AI that keeps calling an
    unknown tool stops at the limit with `tool_error`.
  - `TestResultErrorHandling/process_exit_code_follows_the_error_type`: `errUtils.GetExitCode`
    returns `2` for a tool error and `1` for an AI error, and `errors.Is` finds the sentinel.
- Removed `TestExecutor_ExecuteWithTools_InfrastructureToolError` and the unknown-tool case of
  `TestExecutor_ExecuteWithTools_FailureKeepsUsage`, which asserted the old early stop.
- `go test ./cmd/ai/ ./pkg/ai/executor/` passed. The website build passed.
- Regenerated the help recording with
  `atmos --chdir=demo/casts casts generate screengrabs cli --filter "atmos ai exec --help"`;
  `atmos --chdir=demo/casts casts validate screengrabs cli` passed.
- The `jq` filters in the doc examples were checked against JSON with and without failed tool
  calls, a `max_tokens` stop, a failed run, empty output and malformed JSON.
- Not tested against a real AI provider.

## Follow-ups

None.

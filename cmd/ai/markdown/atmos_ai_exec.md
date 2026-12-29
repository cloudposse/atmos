Execute an AI prompt non-interactively and output the result.

This command is designed for automation, scripting, and CI/CD integration.
It executes a single prompt and outputs the result without any interactive UI.

The prompt can be provided as:
- Command arguments: atmos ai exec "your prompt here"
- Stdin (pipe): echo "your prompt" | atmos ai exec

Output can be formatted as:
- text (default): Plain text response
- json: Structured JSON with metadata
- markdown: Formatted markdown

Exit codes:
- 0: Success
- 1: AI error (API failure, invalid response)
- 2: Tool error - the model was still calling tools when it reached the
  iteration limit (ai.max_tool_iterations, default 25).

A failed tool call does not end the run. The error goes back to the model,
which can retry or work around it. A call to a tool that does not exist gets
the names of the available tools. When the model recovers and finishes, the
command exits with 0, and the failed calls are still listed in tool_calls.

Examples:

```bash
  # Simple question
  atmos ai exec "List all available stacks"

  # With JSON output
  atmos ai exec "Describe the vpc component" --format json

  # Save output to file
  atmos ai exec "Analyze prod stack" --output analysis.json --format json

  # Disable tool execution
  atmos ai exec "Explain Atmos concepts" --no-tools

  # Pipe prompt from stdin
  echo "Validate stack configuration" | atmos ai exec --format json

  # Use in CI/CD pipeline: pass only a confirmed success. Missing or
  # invalid JSON, a failed run, a token-limit stop or a failed tool call
  # all fail the gate. A run without tools has no stop_reason, so its
  # token-limit stop is not detected.
  result=$(atmos ai exec "Check for security issues" --format json)
  if ! echo "$result" | jq -e '
      .success == true
      and .metadata.stop_reason != "max_tokens"
      and ([.tool_calls[]? | select(.success == false)] | length == 0)
    ' > /dev/null; then
    exit 1
  fi
```

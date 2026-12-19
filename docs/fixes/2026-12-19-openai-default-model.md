# Fix: Default OpenAI model is `gpt-6-luna`

**Date:** 2026-12-19

## Summary

The `openai` AI provider uses `gpt-6-luna` when `ai.providers.openai.model` is not set. The previous default,
`gpt-4o`, stops working on January 14, 2027.

## Context

OpenAI [removes](https://developers.openai.com/api/docs/deprecations) `gpt-4o`, `gpt-4o-mini`, `gpt-4.1` and
`gpt-4.1-mini` from its API on January 14, 2027, and recommends `gpt-6-luna` instead (issue #3922). After that date,
every AI command that uses the `openai` provider without a configured model would fail.

A new model name alone is not enough. Atmos sends tools through the Chat Completions API, where
[`gpt-6-luna`](https://developers.openai.com/api/docs/models/gpt-6-luna) supports function calling only with
`reasoning_effort` set to `none`. Its default effort is `medium`.

## Changes

- `pkg/ai/agent/openai/client.go`: `DefaultModel` is `gpt-6-luna`. Requests with tools send `reasoning_effort: none`
  when the model name starts with `gpt-6-luna`. Requests without tools and other models do not send the field,
  because some models reject the value `none`.
- Without tools, `gpt-6-luna` reasons, and reasoning tokens count toward `max_tokens`. When the model reaches the limit
  before it writes an answer, the `openai` provider returns `ErrAITokenLimitReached` with a hint to raise the limit.
  Before, commands such as `atmos ai exec --no-tools` reported success with an empty answer. An answer that is cut off
  is still returned.
- `website/docs/cli/configuration/ai/providers.mdx`: the new default, the removal date, and a note that
  `max_tokens` also covers reasoning tokens.
- GitHub retired GitHub Models on July 30, 2026. The default endpoint of the `github` provider does not work anymore,
  so a new default model would not help and its default is not changed. The docs and `examples/ai` do not recommend it
  anymore, and the GitHub Actions example uses the `openai` provider.
- `docs/prd/atmos-ai.md`: the OpenAI default and examples.

The change is not in the edition journal, as with the earlier default model changes for Gemini (#3553) and for
Anthropic and Bedrock (#3585). An older edition pin could keep `gpt-4o` only until January 14, 2027. After that, the pin
itself would make AI commands fail. `website/docs/cli/configuration/edition.mdx` now says that editions do not cover
the default models of AI providers.

Azure OpenAI is not changed: its model is a deployment name.

## Validation

- `TestClient_ReasoningEffort` checks the request body for each send method, with and without tools, for
  `gpt-6-luna` and for other models.
- `TestClient_TokenLimitReached` checks an empty answer, a cut-off answer, and a response without choices.
- `go test ./pkg/ai/... ./cmd/ai/...`: passed.
- `cd website && npm run build`: passed.
- `golangci-lint` was not run locally; CI runs it.
- The change was not tested against the real OpenAI API.

## Follow-ups

- Decide whether to remove the `github` provider, because GitHub Models is retired.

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
- `website/docs/cli/configuration/ai/providers.mdx`: the new default, the removal date, and a note that
  `max_tokens` also covers reasoning tokens.
- The same page says that GitHub retired GitHub Models on July 30, 2026. The default endpoint of the `github`
  provider does not work anymore, so a new default model would not help and its default is not changed.
- `docs/prd/atmos-ai.md`: the OpenAI default and examples.

The default model is a constant in the provider, not a default configuration value, so it is not in the edition
journal. An older edition could not keep the previous behavior, because the old model is removed.

Azure OpenAI is not changed: its model is a deployment name.

## Validation

- `TestClient_ReasoningEffort` checks the request body for each send method, with and without tools, for
  `gpt-6-luna` and for other models.
- `go test ./pkg/ai/... ./cmd/ai/...`: passed.
- `cd website && npm run build`: passed.
- `golangci-lint` was not run locally; CI runs it.
- The change was not tested against the real OpenAI API.

## Follow-ups

- Decide whether to remove the `github` provider, because GitHub Models is retired.

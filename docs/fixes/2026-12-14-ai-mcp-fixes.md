# Fix: AI and MCP commands, providers, chat and configuration now match their documentation

**Date:** 2026-12-14

## Summary

Many `atmos ai`, `atmos mcp` and AI provider behaviors did not match their documentation or help text. Some
settings were accepted but never read: per-server MCP `timeout`, Azure `api_version`, the claude-code `model`,
`mcp add --transport` and `auto_start`. Some flags were ignored, such as `mcp status <name>`. Some commands
reported success after a failure (`mcp test`, tool failures in `ai exec`). A few tools and prompts silently
dropped content: ATMOS.md without tools, skill prompts in chat, and the command tree tools in `atmos ai`. This
change makes the code do what the documentation says. Where the documentation described something that does not
exist, the documentation is corrected instead.

## Context

- `atmos mcp start` required `ai.enabled`, although `mcp.enabled` is documented as the MCP server's own,
  sufficient opt-in. Its help also named `ai.tools.enabled` as required and called the HTTP transport SSE; the
  server uses Streamable HTTP.
- The AI tool executor capped every tool call at 30 seconds, and the MCP client used fixed limits instead of the
  per-server `timeout`.
- `instructions.NewManager` joined an empty `file` setting onto the base path, so `ai.instructions.enabled: true`
  without `file` read the project directory instead of `ATMOS.md`. Requests without tools never included ATMOS.md.
- The provider `cache` block used plain booleans, so a block that set only one flag could not leave the other at
  its documented default.
- The MCP server builds its own chat-independent tool set (`#3886` permission and masking behavior is kept as is).
  Nothing here weakens the permission checker, masking, consent or skill scoping.

## Changes

- MCP server (`cmd/mcp/server/start.go`, `cmd/mcp/server/markdown/atmos_mcp_start.md`): `atmos mcp start` no
  longer requires `ai.enabled`; `mcp.enabled: true` is the only requirement, and the `ai.tools` permission
  settings still apply. The help no longer lists `ai.enabled`/`ai.tools.enabled` as required and names the HTTP
  transport Streamable HTTP. The comment about tool registration now says that registration stops at the first
  error. Docs: `mcp/start.mdx`, `ai/mcp-server.mdx`, `ai/troubleshooting.mdx`.
- Command tree tools (`cmd/internal/commandtree/`, `cmd/ai/init.go`): `atmos_list_commands` and
  `atmos_command_help` now work in `atmos ai chat`, `ask` and `exec`. The command tree provider is installed there
  as well as in `atmos mcp start`.
- `execute_atmos_command` description (`pkg/ai/tools/atmos/execute_command.go`): it points the model to
  `describe_affected`, the real tool name.
- `atmos ai exec` exit codes (`cmd/ai/exec.go`): tool failures now exit with status 2 as documented. Other
  failures exit with 1. The error unwraps to its cause.
- `--ai` configuration hints (`pkg/ai/analyze/analyze.go`):
  - The API key hints use each client's own variable name, so Grok now shows `XAI_API_KEY`. OpenRouter,
    DeepSeek and Z.AI are included.
  - The hints say that the key is read only through `api_key`.
  - The docs no longer claim that `ATMOS_*_API_KEY` or bare provider variables are read on their own:
    `global-flags.mdx`, `environment-variables.mdx`, `configuration/ai/index.mdx`, `ai/troubleshooting.mdx`.
- Azure OpenAI (`pkg/schema/ai.go`, `pkg/ai/agent/azureopenai/client.go`): new provider setting `api_version`.
  It is sent as the `api-version` query parameter and header. The default stays `2024-02-15-preview`. The schema
  and the provider docs are updated.
- Provider timeouts (docs only): providers have no timeout of their own; the docs now point to the global
  `ai.timeout_seconds`.
- Project instructions (`pkg/ai/instructions/memory.go`, `pkg/ai/executor/executor.go`): an empty
  `ai.instructions.file` now means `ATMOS.md`. `atmos ai ask` and `exec` include ATMOS.md without tools too:
  - providers that take a system prompt get it there;
  - other providers get it ahead of the question.
- Claude Code provider (`pkg/ai/agent/claudecode/client.go`): a configured `model` is passed as `--model`. The
  default leaves the choice to Claude Code.
- Prompt caching flags (`pkg/schema/ai.go`, `pkg/ai/agent/anthropic/client.go`, `pkg/ai/agent/bedrock/cache.go`):
  `cache_system_prompt` and `cache_project_instructions` are independent. Each omitted flag keeps its default
  (`true`), so `cache_system_prompt: false` alone no longer turns ATMOS.md caching off or both back on.
- Inline skills (`pkg/ai/skills/loader.go`): an `ai.skills` entry without a `source` must set `description` and
  `system_prompt`. Otherwise it is skipped with a warning that names the missing settings.
- `ai.tools.mode` schema (`pkg/schema/ai.go`, `pkg/datafetcher/schema/atmos/config/1.0.json`): the schema accepts
  the mode in any letter case, as Atmos does at runtime, and still rejects unknown modes.
- External MCP tool timeouts (`pkg/ai/tools/executor.go`, `pkg/ai/tools/types.go`, `pkg/mcp/client/bridge.go`):
  tools can set their own execution limit. External MCP tools use their server's `timeout`, so a tool call in
  `atmos ai` commands can run longer than the 30-second default for Atmos's own tools.
- `atmos mcp install --all-clients` / `uninstall --all-clients` at project scope:
  - Clients that support only user scope (claude-desktop, windsurf, cline, cline-cli, copilot-cli,
    antigravity) are skipped, with a notice, instead of failing the command.
  - Naming such a client explicitly at project scope still fails, with a hint to use `--scope user`.
- `mcp.servers.<name>.auto_start` and `atmos mcp add --auto-start`: deprecated, because nothing read them.
  The field still loads. The flag is hidden and prints a warning.
- `atmos mcp add --transport` is written to the server `type`. `http` with a command target is rejected, and
  so is `stdio` with a URL target.
- `atmos mcp export` and the MCP config passed to CLI AI providers keep the spelling of env keys. Names that
  differ only in case, such as `TOKEN` and `token`, are no longer merged or upper-cased.
- `atmos mcp export` and project-scope `atmos mcp install` warn when an exported env or header value looks like a
  secret, such as a resolved `!env` credential. The warning names the server and key, never the value.
  References such as `${TOKEN}` are not reported, but a credential of that form that a YAML function such as
  `!env` or `!exec` produced, such as `$hunter`, is. This also covers a map that `!exec` returns for `env`,
  `headers`, or a whole server. Variable names in such a map now keep their case: `DB_PASSWORD` used to reach the
  server as `db_password`.
- `atmos mcp test` exits with status 1 when any check fails.
- `atmos mcp status <name...>` checks only the named servers. An unknown name is an error.
- The per-server MCP `timeout` replaces the fixed 60s and 120s limits. It limits:
  - the start handshake;
  - the tool listing;
  - each tool call;
  - each ping.

  Start returns at the deadline even when an unresponsive HTTP server delays cleanup.
- `atmos mcp restart` fails when the server does not confirm that it stopped (`cmd/mcp/client/restart.go`). Stopping a
  server is limited in time, and the command would otherwise report a clean restart while the server may still run.
  An HTTP server confirms the stop when it accepts the request that closes the session, or answers that it does not
  know the session or does not support the request (404, 405). A redirect confirms nothing until the new location
  answers the same request. An unconfirmed session is closed again before the server is started again, within the
  start timeout. This includes a session whose tool listing failed during the start: `atmos mcp restart` tries to
  close it before it returns the start error. Commands that stop their servers when they exit, such as
  `atmos ai ask`, log a warning when a server does not confirm the stop. `atmos mcp restart` logs it too when the
  start failed.
- Commands that set up AI tools report an invalid `ai.tools.mode` before they start any MCP server
  (`cmd/ai/init.go`). The servers were started first, and the failed command did not stop them. When the tools
  Atmos runs itself are off, as with `atmos ai ask --no-tools`, the mode is not checked there. CLI providers such as
  Claude Code still get the configured MCP servers and keep their own tools in that case.
- An external MCP tool call that times out is reported to the model as having an unknown outcome, not as failed
  (`pkg/mcp/client/session.go`, `bridge.go`, `pkg/ai/executor/executor.go`): the server may still
  run it, so the model is told to check the current state before calling the tool again. The model gets this
  outcome only when it is called again. It is not when the whole request is canceled, or when the call was in
  the last allowed tool iteration: `atmos ai exec` then ends with an iteration-limit error.
- Stdio MCP servers started for `atmos ai` commands keep running after tool registration. Before, they were
  stopped as soon as registration finished.
- `atmos mcp install --yes` overwrites an existing server entry that differs, as `atmos mcp add --yes` does.
- Chat provider switching (docs, `cli/commands/ai/chat.mdx`): switching providers starts a separate conversation
  thread for the new provider, because messages from one provider cannot be replayed to another.
- Chat provider lists (`pkg/ai/tui/chat_providers.go`, `sessions.go`, `pkg/ai/registry/registry.go`):
  - The provider switcher and the create-session form are built from the provider registry. They show the
    providers configured in `ai.providers`, or all registered providers when none of them is configured, so CLI
    providers, OpenRouter, DeepSeek and Z.AI are offered.
  - The session picker's provider filter uses the same list.
- Resumed chat skill (`pkg/ai/tui/chat.go`): `atmos ai chat --session <name>` restores the skill the session was
  using.
- Missing-skills hint (`pkg/ai/tui/chat_welcome.go`): when no skill is installed or configured, the chat shows a
  hint to install skills.
- Auto-compact in chat (`pkg/ai/tui/chat_compact.go`, `chat_ai.go`): with `ai.sessions.auto_compact.enabled`,
  chat sessions compact the stored history before each request. The transcript on screen is unchanged.
  - Input and session switching stay locked until the response arrives, also after the compaction finished.
  - Compacted messages are matched by their storage ID, so a message that was never saved is still sent.
  - A summary and the archive of its messages are stored in one transaction. A compaction that overlaps one
    from another process is discarded (`pkg/ai/session/sqlite_compaction.go`).
  - A summary takes the place of the messages it replaces. `atmos ai ask` and `atmos ai exec` with
    `--session` sent summaries after the recent messages. They are sent as labeled user messages, because
    Anthropic models reject a conversation that starts with an assistant message
    (`pkg/ai/session/manager.go`).
  - Overlapping summaries stored by earlier versions no longer repeat part of the conversation. Archived
    messages that then have no summary are sent as they are.
  - Messages are stored with the time they were added to the chat, so saves that overlap keep their order.
    Each time is later than the one before it, also when the clock is coarse (Windows) or is set back.
  - Summaries, archived messages and active messages keep the order of the conversation, including messages
    that could not be stored.
  - `use_ai_summary` stays off unless it is set, as documented: the messages are not sent to a provider to
    summarize them. When it is set, Atmos passes no MCP servers to the provider that writes the summary:
    a CLI provider would otherwise start all of them, and Claude Code would run their tools without asking.
    A CLI provider can still load the servers in its own settings, as Gemini CLI does in trusted folders.
- Provider of a resumed chat session (`cmd/ai/chat.go`, `pkg/ai/tui/keys.go`, `sessions.go`): a session resumed
  with `--session` or selected in the session picker continues with its own provider. Before, its history was
  sent to the provider that was active. When the session's provider is not available, the chat keeps the
  active provider, which gets only the messages exchanged with it. Auto-compact does not run then, so that provider
  does not get or write a summary of them either.
- Provider of each session message (`pkg/ai/session/sqlite.go`, `manager.go`, `pkg/ai/tui/chat.go`, `sessions.go`,
  `cmd/ai/session_helpers.go`): the session database stores the provider each message was exchanged with, and a
  resumed chat sends a provider only its own messages. Auto-compact summaries cover the whole session, so they
  can still include content from other providers' messages.
  - Before, all messages of a resumed session were taken for messages of the session's provider. The turns of a
    provider that stood in for an unavailable one were later sent to the session's own provider, and after a
    provider switch the earlier provider's messages were sent to the new one.
  - Existing databases get the new column when they are opened. Their messages are assigned to the provider
    their session has then, because the actual one was not stored. The same applies to a message that an earlier
    version adds later, at the moment it is added. When such a session used several providers, a resumed chat can
    send messages from one of them, including the user's prompts, to the session's provider. The user docs say so.
  - `atmos ai ask` and `atmos ai exec` store the provider they used. They still send the whole session.
  - Session exports include the provider of each message. Messages of earlier exports get the session's provider.
- Provider and session changes during a chat request (`pkg/ai/tui/sessions.go`): a change that finishes while a
  request is running is applied when the response has arrived. Before, the rest of the request could go to the
  new provider, and the response could be added to the new session. Selecting the current session again keeps
  the messages of the chat.
- MCP server selection in chat (`cmd/ai/chat.go`, `pkg/ai/tui/chat_providers.go`): `atmos ai chat --mcp <servers>`
  also limits the servers of a CLI provider that the chat switches to. Before, it got all configured servers.
- MCP servers of CLI providers (`pkg/ai/agent/codexcli`, `copilotcli`, `geminicli`): Atmos adds its MCP servers to
  the provider's config file only while a prompt runs. Before, they were added when the client was created, so a
  chat that switched to such a provider and never sent it a prompt left them there. They can still stay there
  when Atmos is stopped during a prompt or cannot restore the file.
- Providers without settings (`cmd/ai/chat.go`, `pkg/ai/tui/chat_providers.go`): a session continues with a
  provider that works without an `ai.providers` entry, such as an auto-detected CLI provider. `Ctrl+P` can
  switch to the providers it offers when `ai.providers` is empty; before, every switch failed.
- Chat requests (`pkg/ai/tui/chat_handlers.go`): the message being sent reaches the provider once instead of
  twice.
- Resumed chat history (`pkg/ai/tui/chat.go`, `sessions.go`): a resumed conversation sends the stored user
  messages as well as the assistant messages.
- Session export and import context (`pkg/ai/session/export.go`, `import.go`):
  - `atmos ai sessions export --context` includes the project instructions file, the working directory and
    the files recorded for the session.
  - `atmos ai sessions import` stores the context only when `--context` is set (the default).
  - An import stores the whole session, and deletes the one `--overwrite` replaces, in one transaction. A failed or
    interrupted import changes nothing, and a running chat never lists or opens a partial session.
  - `--overwrite` reads the state of the existing session (its messages, name, settings, summaries and context) at one
    point in time, after it loaded and checked the checkpoint. The import fails when another process changed the session
    after that moment. Earlier changes are part of the session that is replaced, and a chat that keeps running cannot
    save to a replaced session, so close the chat before the import.
- Chat system prompt without tools (`pkg/ai/tui/chat_ai.go`): chat always sends the skill's system prompt and
  ATMOS.md, also when no tools are registered. ATMOS.md is sent once instead of twice. OpenAI-compatible
  providers and Bedrock leave out an empty tool list, as Anthropic does (`pkg/ai/agent/base/openaicompat/convert.go`,
  `pkg/ai/agent/bedrock/client.go`).
- Anthropic system messages (`pkg/ai/agent/anthropic/client.go`): system messages in the conversation history
  are sent in the request's `system` field instead of being dropped. An empty tool list is no longer sent.
- `atmos ai skill update` help (`cmd/ai/skill/markdown/atmos_ai_skill_update.md`, `cmd/ai/skill/update.go`) and
  the `atmos-ai` agent skill (`agent-skills/skills/atmos-ai/SKILL.md`) match the documented behavior:
  - `update` refreshes skills installed from Git repositories too;
  - `--path` adds a manual destination alongside the canonical copy.

  The agent skill also reflects the MCP server requirement, API key handling and the MCP export and
  status/test behavior above.
- LSP (`cmd/lsp/command.go`, `website/docs/lsp/*.mdx`, `website/docs/cli/configuration/lsp/index.mdx`):
  - The `atmos lsp start` help no longer lists go-to-definition, which is not implemented.
  - The LSP docs say that the LSP client is not yet connected to Atmos AI, so the `lsp` section has no
    effect.

## Validation

- `go build ./...`: passed.
- `go vet` on every changed package: clean.
- `gofumpt -l` on every changed Go file: clean.
- `go test` passed on:
  - every changed package;
  - `./pkg/ai/...`, `./pkg/mcp/...`, `./cmd/mcp/...` and `./cmd/ai/...`;
  - `./pkg/datafetcher/...`, `./pkg/config/...` and `./cmd/aws/...`.
- New tests cover each fix. Among them:
  - `TestSetupMCPServer_AINotEnabled`;
  - `TestInitializeAIToolsAndExecutor_CommandTreeToolsWork` and `TestInstallProvidesRegisteredCommands`;
  - `TestExecuteAtmosCommandTool_DescriptionNamesRealTools`;
  - `TestExitWithError_ExitCodeAndUnwrap`;
  - `TestValidateAIConfig_APIKeyHintNamesClientEnvVar`;
  - `TestNewClient_SendsConfiguredAPIVersion` and `TestResolveAPIVersion`;
  - `TestExecuteSimple_IncludesProjectInstructions` and `TestNewManager_EmptyFilePathDefaultsToAtmosMD`;
  - `TestBuildArgs_Model`;
  - `TestConvertToolsToOpenAIFormat_Empty` and `TestSendMessageWithToolsAndHistory_ToolsField`;
  - `TestCacheConfig_OmittedFieldsKeepDefaults` and `TestAICacheSettings_BlockDefaults`;
  - `TestLoadSkills_InlineSkillRequiresDescriptionAndSystemPrompt`;
  - `TestAIToolsModeSchemaIsCaseInsensitive`;
  - `TestExecute_UsesToolTimeout` and `TestBridgedTool_TimeoutFollowsServerConfig`;
  - the MCP client tests in `pkg/mcp/client/session_conn_test.go`, `pkg/mcp/install/all_clients_scope_test.go` and
    `cmd/mcp/client`;
  - the chat and session tests in `pkg/ai/tui` and `pkg/ai/session`.
- The new tests use generated mocks or local test servers only, and isolate `HOME` and the XDG directories where
  they touch user configuration.
- `go generate ./pkg/config/schema` regenerated `pkg/datafetcher/schema/atmos/config/1.0.json`.
- `golangci-lint` was not run locally; CI runs it.
- Help screengrabs regenerated for `atmos mcp` and `atmos lsp start`, where the help changed; `atmos casts validate screengrabs cli` passed. The `atmos ai skill` subcommands have no screengrabs.
- `cd website && npm run build`: passed, with no new broken links or anchors.

## Follow-ups

- The Bedrock client drops system messages from the conversation history, as the Anthropic client did. Chat no
  longer relies on them, but providers called through history-only paths could still lose them.

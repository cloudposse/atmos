# Resources

Study links for the Atmos Certified Specialist - AI & MCP (ACS-AI-001), organized by exam domain in the same order as
the exam guide. Each domain lists the atmos.tools docs pages first, then the CLI reference pages, then runnable
examples from the Atmos repository. The exam tests Atmos v1.236.x with `edition: "2026-12"`. It assumes the Associate
material plus the basics of AI assistants and the Model Context Protocol, so the links here go deeper: the `ai` section
and its providers, project instructions and sessions, `atmos ai ask`, `chat` and `exec`, the global `--ai` analysis,
tools and permissions, Atmos as an MCP server, external MCP servers, agent skills and the language server. The
`atmos ai`, `atmos mcp` and `atmos lsp` commands are marked experimental in this version. A few docs passages are under
review; where the study notes say "check the current docs", the exam does not test that point.

## General

Refresh the Associate material first, then use the three overview pages (Atmos AI, MCP and LSP) and the AI
configuration reference as the backbone of your study.

### Getting started

- [Atmos Certified Associate resources](/certifications/atmos-certified-associate/resources) - the Associate study
  links; everything they cover is assumed knowledge here.
- [Atmos Certified Specialist - Security & Identity resources](/certifications/atmos-certified-specialist-security-identity/resources) -
  optional background on Atmos Auth identities, secrets and masking, which MCP servers and AI tools build on.
- [Atmos AI](/ai) - the agent harness, MCP in both directions, command analysis and agent skills on one page.
- [MCP](/mcp) - Atmos as an MCP client, as an MCP server, and as a hub that installs servers into AI clients.
- [Atmos LSP](/lsp) - the language server and the LSP client configuration.
- [AI configuration](/cli/configuration/ai) - the `ai` section of `atmos.yaml`.
- [atmos ai](/cli/commands/ai/usage) - the AI command family.

### Cheat sheets and glossary

- [Atmos Cheatsheet](/cheatsheet) - one page of the most common configuration and commands.
- [Glossary](/terms) - definitions of the terms used across the docs and the exam.
- [Environment variables](/cli/environment-variables) - every `ATMOS_*` variable, including the `ATMOS_AI_*` ones.
- [Global flags](/cli/global-flags) - `--ai`, `--skill`, `--profile`, `--chdir` and the logging flags.

### Examples and agent skills

- [Example projects](/examples) - browse every runnable example in the repository, with file viewer and README.
- [Agent Skills](/ai/skills) - the directory of Atmos agent skills, condensed references for each Atmos subsystem.

## 1. AI configuration and providers

### Docs

- [AI configuration](/cli/configuration/ai) - `enabled`, `default_provider`, timeouts, tool iterations, history limits
  and the top-level structure.
- [Global settings](/cli/configuration/ai#global-settings) - every top-level `ai` key with its default.
- [Conversation history management](/cli/configuration/ai#conversation-history-management) - `max_history_messages`,
  `max_history_tokens` and auto-compact.
- [Context discovery](/cli/configuration/ai#context-discovery) - the `ai.context` settings for automatic file
  discovery.
- [AI providers](/cli/configuration/ai/providers) - provider settings, supported providers and their authentication.
- [CLI providers](/cli/configuration/ai/providers#cli-providers) - Claude Code, Codex, Copilot, opencode and Gemini CLI
  as subprocess providers.
- [Default provider](/cli/configuration/ai/providers#default-provider) - auto-detection order and the `anthropic`
  fallback.
- [CLI provider settings](/cli/configuration/ai/providers#cli-provider-settings) - `binary`, `max_turns`,
  `max_budget_usd`, `full_auto` and `allowed_tools`.
- [AWS Bedrock](/cli/configuration/ai/providers#aws-bedrock) - region in `base_url`, AWS credentials and the global
  inference profile.
- [Azure OpenAI](/cli/configuration/ai/providers#azure-openai) - deployment names and the resource endpoint.
- [GitHub Models in GitHub Actions](/cli/configuration/ai/providers#github-models-in-github-actions-zero-secrets) - the
  zero-secret CI provider.
- [Token caching](/cli/configuration/ai/providers#token-caching) - prompt caching of the system prompt and project
  instructions.
- [Agent harness](/ai#agent-harness) - API providers versus CLI providers and when to use which.
- [Instructions](/cli/configuration/ai/instructions) - ATMOS.md project instructions.
- [Instructions vs. context sharing](/cli/configuration/ai/instructions#instructions-vs-context-sharing) - which one to
  use for what, and their privacy trade-offs.
- [Sessions configuration](/cli/configuration/ai/sessions) - session persistence, the session picker and auto-compact.
- [Session storage](/cli/configuration/ai/sessions#session-storage) and
  [Backup and restore](/cli/configuration/ai/sessions#backup-and-restore) - the local SQLite database.
- [Auto-compact settings](/cli/configuration/ai/sessions#auto-compact-settings) - trigger threshold, compact ratio and
  preserved messages.
- [Profiles](/cli/configuration/profiles) - switching AI settings per environment.
- [AI features are not enabled](/ai/troubleshooting#ai-features-are-not-enabled) and
  [CLI provider binary not found](/ai/troubleshooting#cli-provider-binary-not-found) - the first errors to recognize.

### CLI reference

- [atmos ai sessions](/cli/commands/ai/sessions) - `list`, `clean`, `export` and `import`.
- [describe config](/cli/commands/describe/config) - the merged `atmos.yaml`, to confirm which `ai` settings were
  honored.
- [validate schema](/cli/commands/validate/schema) - schema validation of `atmos.yaml`.

### Examples

- [ai](/examples/ai) - multi-provider AI configuration with sessions, project instructions and mock components.
- [ai-claude-code](/examples/ai-claude-code) - Claude Code as a CLI provider with MCP pass-through.
- [config-profiles](/examples/config-profiles) - profiles that override `atmos.yaml` settings locally and in CI.

## 2. Using Atmos AI

### Docs

- [AI-powered command analysis](/ai#ai-powered-command-analysis) - `--ai` and `--skill` on any command.
- [Global flags](/cli/global-flags) - the `--ai` and `--skill` flags and their environment variables.
- [AI-powered analysis examples](/cli/global-flags#ai-powered-analysis-examples) - combining skills and environment
  variables.
- [AI integration environment variables](/cli/global-flags#ai-integration-environment-variables) - `ATMOS_AI` and
  `ATMOS_SKILL`.
- [Using skills in the TUI](/cli/configuration/ai/skills#using-skills-in-the-tui) - the skill picker in chat.
- [Session picker](/cli/configuration/ai/sessions#session-picker-ctrll) - switching, renaming and deleting sessions.
- [atmos.ai](/functions/automation/atmos.ai) - running `atmos ai` from scripts.
- [atmos.mcp](/functions/automation/atmos.mcp) - running `atmos mcp` from scripts.
- [atmos.run](/functions/automation/atmos.run) - process options, results and errors shared by every wrapper.
- [Flag translation](/functions/automation/atmos.run#flag-translation) - how a `flags` dictionary becomes command-line
  flags.
- [Query defaults](/functions/automation/atmos.run#query-defaults) - which wrappers capture JSON by default and which do
  not.

### CLI reference

- [atmos ai](/cli/commands/ai/usage) - the command family, `--ai` and `--skill`.
- [atmos ai ask](/cli/commands/ai/ask) - one-off questions, flags and streams.
- [Follow-up questions](/cli/commands/ai/ask#follow-up-questions),
  [Questions from the AI](/cli/commands/ai/ask#questions-from-the-ai) and
  [Empty answers](/cli/commands/ai/ask#empty-answers) - interactive behavior of ask.
- [atmos ai chat](/cli/commands/ai/chat) - the interactive chat and its flags.
- [Keyboard shortcuts](/cli/commands/ai/chat#keyboard-shortcuts) and
  [History navigation](/cli/commands/ai/chat#history-navigation) - chat keys.
- [atmos ai exec](/cli/commands/ai/exec) - non-interactive runs for scripts and CI.
- [Output formats](/cli/commands/ai/exec#output-formats) and [JSON format](/cli/commands/ai/exec#json-format) - text,
  JSON and Markdown output.
- [CI/CD integration](/cli/commands/ai/exec#cicd-integration) and
  [Claude Code tool permissions](/cli/commands/ai/exec#claude-code-tool-permissions) - exec in pipelines.

### Examples

- [ai](/examples/ai) - try `atmos ai ask`, `chat` and the global `--ai` flag against mock components.

## 3. Tools, permissions and safety

### Docs

- [AI tools](/cli/configuration/ai/tools) - the `ai.tools` section, the tool list and permissions.
- [How tool calling works](/cli/configuration/ai/tools#how-tool-calling-works) and
  [What gets sent to the AI provider](/cli/configuration/ai/tools#what-gets-sent-to-the-ai-provider) - metadata first,
  tool output only after a call.
- [Tool settings](/cli/configuration/ai/tools#tool-settings) - `enabled`, `mode`, `allowed`, `restricted` and
  `blocked`.
- [Available tools](/cli/configuration/ai/tools#available-tools) - every Atmos tool and whether it requires
  confirmation.
- [Permission modes](/cli/configuration/ai/tools#permission-modes) - `require_confirmation`, `allow` and `yolo`.
- [Permission prompts](/cli/configuration/ai/tools#permission-prompts) and
  [Persistent permission cache](/cli/configuration/ai/tools#persistent-permission-cache) - the four choices and
  `.atmos/ai.settings.local.json`.
- [Command-scoped approvals for Bash](/cli/configuration/ai/tools#command-scoped-approvals-for-bash) - how Claude Code
  approvals are remembered.
- [Non-interactive runs](/cli/configuration/ai/tools#non-interactive-runs) - approvals without a terminal.
- [Claude Code tool approval](/cli/configuration/ai/providers#claude-code-tool-approval) - which Claude Code requests
  reach the Atmos permission system.
- [Web search](/cli/configuration/ai#web-search) and
  [Web search configuration](/cli/configuration/ai/tools#web-search-configuration) - DuckDuckGo, Google Custom Search
  and the `https` rule.
- [Privacy and security](/cli/configuration/ai/providers#privacy-and-security) - where each kind of provider sends data.
- [Security best practices](/cli/configuration/ai#security-best-practices) and
  [Provider security best practices](/cli/configuration/ai/providers#security-best-practices) - handling API keys.
- [Session privacy and security](/cli/configuration/ai/sessions#privacy-and-security) - what is stored and when it is
  sent again.
- [Masking](/cli/configuration/settings/mask) - which environment values are masked automatically.
- [Secrets](/cli/configuration/secrets) - keeping secrets out of stack files.

### CLI reference

- [atmos ai ask](/cli/commands/ai/ask#tool-approval) - tool approval during a question.
- [atmos ai exec](/cli/commands/ai/exec#claude-code-tool-permissions) - permission policies for unattended runs.

### Examples

- [ai](/examples/ai) - a tools configuration with permission settings on mock components.

## 4. Atmos as an MCP server

### Docs

- [MCP server integration](/ai/mcp-server) - enabling the server, available tools, client setup and transports.
- [Available tools](/ai/mcp-server#available-tools) - a sample of the tools the server exposes.
- [Client setup](/ai/mcp-server#client-setup) - desktop apps, IDEs and CLI tools.
- [Security considerations](/ai/mcp-server#security-considerations), [stdio transport](/ai/mcp-server#stdio-transport-default)
  and [HTTP transport](/ai/mcp-server#http-transport) - choosing and protecting a transport.
- [Docker](/ai/mcp-server#docker) - running the server in a container.
- [As a server](/mcp#as-a-server) and [As a client vs. as a server](/mcp#as-a-client-vs-as-a-server) - the two MCP
  directions.
- [MCP configuration](/cli/configuration/mcp) and
  [MCP server configuration](/cli/configuration/mcp#mcp-server-configuration) - `mcp.enabled` and tool settings.
- [MCP server note](/cli/configuration/ai/tools#mcp-server-note) - how `ai.tools` relates to `atmos mcp start`.
- [Claude Code integration](/ai/claude-code-integration) - Claude Code with the Atmos MCP server and subagents.
- [AI assistants](/projects/setup-editor/ai-assistants) - agent skills for Claude Code and other assistants.
- [Profiles](/cli/configuration/profiles) - enabling the server for one profile only.
- [Experimental features](/cli/configuration/settings/experimental) - the experimental gate for `atmos mcp`.
- [MCP server troubleshooting](/ai/troubleshooting#mcp-server) and
  [MCP server connection issues](/ai/mcp-server#troubleshooting) - common setup errors.
- [Claude Code subagents](/ai/troubleshooting#claude-code-subagents) - MCP tool naming in subagents.

### CLI reference

- [atmos mcp start](/cli/commands/mcp/start) - transports, host and port.
- [atmos mcp install](/cli/commands/mcp/install) - writing server entries into AI client config files.
- [atmos mcp uninstall](/cli/commands/mcp/uninstall) - removing them again.

### Examples

- [mcp-for-ai-coding-assistants](/examples/mcp-for-ai-coding-assistants) - Atmos's own server and shared servers for
  Claude Code, Cursor, Gemini CLI and Codex.

## 5. External MCP servers

### Docs

- [MCP](/mcp) - Atmos as an MCP client and hub.
- [Built-in presets](/mcp#built-in-presets) - `self` and `atmos-pro`.
- [Transport types](/mcp#transport-types) - `stdio` and `http`.
- [Installing into your client](/mcp#installing-into-your-client) and [Managing servers](/mcp#managing-servers) - the
  management commands at a glance.
- [MCP configuration](/cli/configuration/mcp) - the `mcp.servers` reference.
- [External MCP server connections](/cli/configuration/mcp#external-mcp-server-connections) and
  [Server configuration](/cli/configuration/mcp#server-configuration) - entry fields and Atmos extensions.
- [YAML functions in env values](/cli/configuration/mcp#yaml-functions-in-env-values) - `!env`, `!exec` and friends in
  `env`.
- [Auth integration](/cli/configuration/mcp#auth-integration) - credential injection with `identity`.
- [Toolchain integration](/cli/configuration/mcp#toolchain-integration) - resolving `uvx` and `npx` through the
  toolchain.
- [CLI provider MCP pass-through](/cli/configuration/mcp#cli-provider-mcp-pass-through) and
  [MCP pass-through](/cli/configuration/ai/providers#mcp-pass-through) - servers handed to CLI providers.
- [Smart routing](/cli/configuration/mcp#smart-routing) - selecting servers per question.
- [Example: AWS MCP servers](/cli/configuration/mcp#example-aws-mcp-servers) - a multi-server configuration.
- [Auth configuration](/cli/configuration/auth) - the identities that `identity` refers to.
- [Toolchain configuration](/cli/configuration/toolchain) - pinning tools such as `uv`.

### CLI reference

- [atmos mcp add](/cli/commands/mcp/add) and [atmos mcp remove](/cli/commands/mcp/remove) - editing `mcp.servers`.
- [atmos mcp list](/cli/commands/mcp/list) - configured servers, without starting them.
- [atmos mcp status](/cli/commands/mcp/status) - live status of every server.
- [atmos mcp test](/cli/commands/mcp/test) - a step-by-step check of one server.
- [atmos mcp tools](/cli/commands/mcp/tools) - the tools of one server.
- [atmos mcp restart](/cli/commands/mcp/restart) - the stop-and-start check.
- [atmos mcp export](/cli/commands/mcp/export) - writing `.mcp.json` or Codex TOML.
- [auth login](/cli/commands/auth/login) and [auth exec](/cli/commands/auth/exec) - logging in to an identity and the
  wrapper used for exported servers.
- [toolchain install](/cli/commands/toolchain/install) - installing pinned tools.

### Examples

- [mcp](/examples/mcp) - AWS MCP servers declared once and used from Atmos AI and AI clients.
- [mcp-for-ai-coding-assistants](/examples/mcp-for-ai-coding-assistants) - exporting shared servers for each client,
  with a pinned toolchain.
- [ai-claude-code](/examples/ai-claude-code) - MCP servers with Atmos Auth passed through to Claude Code.

## 6. Agent skills and the language server

### Docs

- [Agent skills](/ai#agent-skills) - what skills are and how they pair with MCP.
- [Agent Skills directory](/ai/skills) - every bundled Atmos skill.
- [Skills configuration](/cli/configuration/ai/skills) - the `ai.skills` section and `default_skill`.
- [Declarative sources](/cli/configuration/ai/skills#declarative-sources) - `source` entries, locks and ownership.
- [Declare, then install](/cli/configuration/ai/skills#declare-then-install),
  [Locks and updates](/cli/configuration/ai/skills#locks-and-updates) and
  [Ownership and removal](/cli/configuration/ai/skills#ownership-and-removal) - the declarative workflow.
- [AI assistants](/projects/setup-editor/ai-assistants) - installing skills for Claude Code and vendoring them for
  other tools.
- [Atmos LSP](/lsp) - overview of the language server.
- [LSP server](/lsp/lsp-server) - features, transports, editor setup, security and limitations.
- [Transport options](/lsp/lsp-server#transport-options) and [Security](/lsp/lsp-server#security) - choosing and
  protecting a transport.
- [Current limitations](/lsp/lsp-server#current-limitations) - what the server does not do yet.
- [LSP client](/lsp/lsp-client) - configuring external language servers in the `lsp` section.
- [LSP configuration](/cli/configuration/lsp) - `lsp.enabled` and `lsp.servers`.

### CLI reference

- [atmos ai skill](/cli/commands/ai/skill) - `install`, `list`, `update`, `uninstall` and the declarative commands.
- [atmos ai skill install](/cli/commands/ai/skill#atmos-ai-skill-install) and
  [atmos ai skill list](/cli/commands/ai/skill#atmos-ai-skill-list) - offline installs and the catalog.
- [atmos ai skill update](/cli/commands/ai/skill#atmos-ai-skill-update) and
  [atmos ai skill uninstall](/cli/commands/ai/skill#atmos-ai-skill-uninstall) - keeping skills current and removing
  them.
- [Declarative management](/cli/commands/ai/skill#declarative-management) and
  [Sync flags](/cli/commands/ai/skill#sync-flags) - `add`, `set`, `remove` and `sync`.
- [vendor pull](/cli/commands/vendor/pull) - vendoring the agent skills into a project.
- [atmos lsp start](/cli/commands/lsp/start) - transports and the listen address.
- [validate schema](/cli/commands/validate/schema) - the same schema checks the LSP server applies to `atmos.yaml`.

### Examples

- [ai](/examples/ai) - a small AI project to try `atmos ai skill list` and the chat skill picker against.

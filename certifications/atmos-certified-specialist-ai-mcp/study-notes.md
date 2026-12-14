# Study Notes

These notes teach the 21 objectives of the Atmos Certified Specialist - AI & MCP (ACS-AI-001), domain by domain and in
objective order. Facts are for Atmos v1.236.x with `edition: "2026-12"`. The Associate material and the basics of AI
assistants and the Model Context Protocol (MCP) are assumed: the notes move straight to what a team running AI with
Atmos must get right - which provider, command or setting fits, where configuration is read and where things are
stored, what a field does and its default, what a command does and does NOT do, and the order things happen in.
The `atmos ai`, `atmos mcp` and `atmos lsp` commands are marked experimental in this version; the notes describe their
documented behavior. The exam tests configuration and documented behavior only, never what a model answers.

A few behaviors are under review in this version: the docs and the binary may disagree, and a fix is planned. Where the
notes say **check the current docs**, the exam does not test that point. Read the linked docs pages for each section,
and try the offline checks on the [ai](/examples/ai) and [mcp](/examples/mcp) examples: `atmos describe config --format
json --query .ai` (also `.mcp`, `.lsp`), `atmos validate schema`, `atmos mcp list`, `atmos ai skill list` and
`--help=all` on any command. None of them calls an AI provider or starts a server.

## 1. AI configuration and providers (20%)

### 1.1 The `ai` section of `atmos.yaml`

**One switch turns AI on.** Every AI command checks `ai.enabled` (default `false`) before it does anything else.
Setting other keys does not turn AI on: a config with `ai.sessions.enabled: true`, a `default_provider` and a
`providers` entry with a key still fails `atmos ai ask`, `chat`, `exec` and `atmos ai sessions ...` with
`AI features are not enabled` and the hint `atmos config set ai.enabled true`. There is no `ATMOS_AI_ENABLED`
variable: exporting it changes nothing, and `describe config --query .ai` does not show `enabled`.

```yaml
# atmos.yaml
ai:
  enabled: true
  default_provider: anthropic
  providers:
    anthropic:
      model: claude-sonnet-4-6
      api_key: !env ANTHROPIC_API_KEY
```

**Where the `ai` section is read.** `ai` is Atmos CLI configuration. It is read from `atmos.yaml` and from the files
merged into it (imports, `.atmos.d/` and `atmos.d/` fragments, profiles), never from stack manifests. An `ai:` block
written in a stack manifest is ignored: `atmos validate stacks` still passes, `describe config --query .ai` shows
`null`, and AI stays disabled. Per-environment AI settings belong in [profiles](/cli/configuration/profiles).

**Profiles deep-merge into `ai`.** A profile sets only what changes. With this base and profile:

```yaml
# atmos.yaml
ai:
  enabled: true
  default_provider: claude-code
  providers:
    claude-code: {max_turns: 10}
    anthropic: {model: claude-sonnet-4-6, max_tokens: 2048}
```

```yaml
# profiles/ci/atmos.yaml
ai:
  default_provider: anthropic
  providers:
    anthropic: {max_tokens: 8192}
```

`atmos describe config --profile=ci --format json --query .ai` shows `default_provider: anthropic`,
`anthropic.model: claude-sonnet-4-6` (kept from the base), `anthropic.max_tokens: 8192`, and the `claude-code` entry is
still there. Without the profile, `default_provider` stays `claude-code`. Put the flag after the command word, in the
`--profile=<name>` form.

**`model` belongs to a provider.** The model is `ai.providers.<name>.model`; the `ai` section has no top-level `model`
key. A top-level `ai.model: ...` is silently dropped when `atmos.yaml` is loaded (it is not in `describe config`),
`atmos validate schema` still passes, and the provider keeps the model from its own entry or its built-in default.
`default_provider` takes a provider name only; a `provider/model` value does not pick a model.

**Global settings worth knowing:**

| Key | Default | What it does |
|---|---|---|
| `enabled` | `false` | Gate for every AI command |
| `default_provider` | unset | Provider name; unset or `auto` means auto-detection (1.2) |
| `timeout_seconds` | `60` | Bounds an `atmos ai ask` / `exec` run; also the HTTP request timeout of API providers |
| `max_tool_iterations` | `25` | Tool rounds per request when Atmos runs the tool loop (API providers) |
| `max_history_messages` | `0` (unlimited) | Messages of chat history sent with each request |
| `max_history_tokens` | `0` (unlimited) | Approximate tokens of chat history sent with each request |
| `send_context` | `false` | `atmos ai ask` attaches stack configuration to the prompt (3.3) |
| `max_context_files` / `max_context_lines` | `10` / `500` | Limits of the stack-file fallback when context is gathered |

**`timeout_seconds`.** With the `claude-code` provider it counts only the AI's working time: time spent waiting for you
at an Atmos tool-approval prompt does not count, and a timeout or cancel terminates the provider and its child
processes. `atmos ai ask` has no `--timeout` flag.

**`max_tool_iterations`.** A request that needs more tool rounds than the limit (for example an IAM audit across many
regions) ends with `exceeded maximum tool execution iterations (25)`. Raise `ai.max_tool_iterations`. Raising
`max_tokens` changes the length of each reply, raising `providers.claude-code.max_turns` changes Claude Code's own
agent loop, and raising `timeout_seconds` changes a time limit, not a count.

**History limits.** By default `atmos ai chat` sends the full conversation with every request. When both limits are
set, the stricter one wins: Atmos drops the oldest messages until the kept window satisfies both the message count and
the approximate token count. The limits only trim what is sent; they do not delete messages from the saved session. The
docs warn that very low values (4-6 messages) lose context and suggest starting with 20-30.

**`max_tokens`** (per provider) is the maximum number of tokens in each AI response, roughly 1000 tokens per 750 words.
It does not limit the history, the context window or the number of tool calls. Always write it as `max_tokens`: for
OpenAI models that need `max_completion_tokens` (o3, o4-mini, newer models such as gpt-5), Atmos sends the value as
`max_completion_tokens` itself. There is no `max_completion_tokens` key. For per-provider defaults of `max_tokens`,
check the current docs.

**Gathering stack context.** When Atmos gathers stack context (`atmos ai ask` with `send_context: true`, `atmos ai exec
--context`), it first tries automatic discovery: `ai.context.enabled: true` with `ai.context.auto_include` globs,
honoring `context.exclude`, capped by `context.max_files` (default 100) and `context.max_size_mb` (default 10). Only if
discovery yields no files (discovery off, or `auto_include` empty) does it fall back to reading stack files from the
stacks folder, capped by the top-level `ai.max_context_files` (default 10) and `ai.max_context_lines` (default 500 lines
per file, the rest truncated). The two paths are never combined, `max_context_files` does not limit discovered files,
and `context.exclude` does not filter the fallback. Set `context.enabled` explicitly when you rely on discovery; for
the defaults of the other `context.*` keys, check the current docs.

See [AI configuration](/cli/configuration/ai), [Atmos AI](/ai), [Conversation history
management](/cli/configuration/ai#conversation-history-management) and [Context
discovery](/cli/configuration/ai#context-discovery).

### 1.2 API providers and CLI providers

Atmos talks to two kinds of providers:

| Kind | Provider keys | Who runs the tool loop | Authentication |
|---|---|---|---|
| API providers | `anthropic`, `openai`, `gemini`, `github`, `grok`, `openrouter`, `deepseek`, `zai`, `ollama`, `bedrock`, `azureopenai` | Atmos (it calls the tools and sends results back) | Per provider: API key, GitHub token, AWS credentials, none for Ollama |
| CLI providers | `claude-code` (`claude`), `codex-cli` (`codex`), `copilot-cli` (`copilot`), `opencode` (`opencode`), `gemini-cli` (`gemini`) | The CLI tool itself | The tool's own login or subscription; no key in `atmos.yaml` |

**Auto-detection.** With `ai.enabled: true` and `default_provider` unset (or `auto`), Atmos picks the first CLI
provider whose default binary is on `PATH`, in this order: `claude-code`, `codex-cli`, `copilot-cli`, `opencode`,
`gemini-cli`. If none is found it falls back to `anthropic`, which then needs an `api_key`. The first match wins
silently (no prompt), and an explicit `default_provider` always wins over detection. With only `codex` and `gemini`
installed, Atmos picks `codex-cli`.

**`binary` is not used for detection.** Detection only looks up each CLI's default binary name on `PATH`. A
`providers.<cli>.binary` path (for example `/opt/tools/claude`) is used to run the tool, never to detect it. When a CLI
lives outside `PATH`, also set `default_provider` to that CLI, or Atmos falls through to another CLI or to `anthropic`.

**Atmos never installs or logs in to CLI tools.** It assumes `claude`, `codex`, `copilot`, `opencode` or `gemini` is
already installed and authenticated. With an explicit `default_provider: claude-code` on a runner without `claude`, the
command fails with `CLI provider binary not found` (with an install hint); there is no fallback to another provider.
For CI, the docs recommend API providers (no interactive login).

**Providers that need no API key or token at all:**

- `ollama` - a local server with no authentication (`base_url` defaults to `http://localhost:11434/v1`).
- `bedrock` - uses AWS credentials from the AWS SDK credential chain (environment, profile or IAM role).
- CLI providers such as `claude-code` - the CLI uses its own subscription login.

`github` needs a GitHub token, `openrouter` an OpenRouter key, and the `gemini` API provider a Gemini key (the keyless
Google-account option is the separate `gemini-cli` CLI provider). Reference keys with `api_key: !env <VAR>` (3.3).

**AWS Bedrock.** `base_url` holds the AWS **region** (for example `base_url: "eu-west-1"`), not a URL; unset means
`us-east-1`. There is no `api_key`. When `bedrock.model` is unset, Atmos uses the global cross-region inference profile
`global.anthropic.claude-sonnet-5` (earlier versions used a foundation model ID). An IAM policy that allows only a
foundation-model ARN then returns AccessDenied: global inference needs `bedrock:InvokeModel` on three resources - the
inference profile in the region, the foundation model in the region, and the global foundation model
(`arn:aws:bedrock:::foundation-model/...`). The alternative is to set `model` to an ID the policy already allows (needed
in GovCloud, which has no global profiles). The `global.` prefix routes across regions; an `anthropic.` prefix is a
regional model.

**Azure OpenAI.** The provider key is `azureopenai`. `model` is the Azure **deployment name** from the portal, not the
OpenAI model name, and `base_url` (`https://<resource>.openai.azure.com`) is mandatory: it has no default and Atmos
refuses to build the client without it. For API-version settings, check the current docs.

**GitHub Models (`github`).** An OpenAI-compatible provider with model IDs in `publisher/model` form (for example
`openai/gpt-4o-mini`) and the default endpoint `https://models.github.ai/inference` (override `base_url` only for GitHub
Enterprise). It is the zero-secret CI option: give the job `permissions: models: read`, pass the built-in token and
reference it.

```yaml
# .github/workflows/review.yaml (excerpt)
permissions:
  contents: read
  models: read
env:
  GITHUB_TOKEN: ${{ github.token }}
```

```yaml
# atmos.yaml
ai:
  enabled: true
  default_provider: github
  providers:
    github:
      model: openai/gpt-4o-mini
      api_key: !env GITHUB_TOKEN
```

**CLI provider settings.**

| Setting | Applies to | Effect |
|---|---|---|
| `binary` | All CLI providers | Path of the CLI (default: found on `PATH`) |
| `max_turns` | `claude-code` | Passed as `--max-turns` (5 when unset) |
| `max_budget_usd` | `claude-code` | Passed as `--max-budget-usd` |
| `allowed_tools` | `claude-code` | Claude Code tools pre-approved without a prompt (3.2) |
| `full_auto` | `codex-cli`, `copilot-cli`, `opencode` | Automatic tool approval in that CLI; the `claude-code` client never reads it |

`max_tokens` and `base_url` are API-provider settings; the `claude-code` client manages tokens itself and reads
neither. For how `model` is passed to each CLI, check the current docs.

**Gemini CLI and MCP.** Google blocks MCP in `gemini-cli` for all personal Google accounts, whatever the subscription
tier (a server-side restriction, not an Atmos setting). A team that needs MCP tools through a CLI provider with
personal accounts picks `claude-code`, `codex-cli`, `copilot-cli` or `opencode` (full MCP); `gemini-cli` is fine for
prompt-only use. API providers can also use MCP servers in Atmos.

See [AI providers](/cli/configuration/ai/providers), [Default provider](/cli/configuration/ai/providers#default-provider),
[AWS Bedrock](/cli/configuration/ai/providers#aws-bedrock), [Azure OpenAI](/cli/configuration/ai/providers#azure-openai),
[GitHub Models in GitHub Actions](/cli/configuration/ai/providers#github-models-in-github-actions-zero-secrets) and
[Agent harness](/ai#agent-harness).

### 1.3 Project instructions (ATMOS.md)

Project instructions give the AI the team's own knowledge in every conversation: naming patterns, common commands,
conventions.

```yaml
ai:
  instructions:
    enabled: true          # default false
    file: ATMOS.md         # set it explicitly
```

- **Opt-in.** `ai.instructions.enabled` defaults to `false`; until it is `true` the file is never loaded. Instructions
  load independently of sessions and of context discovery.
- **The file path.** `file` can be any Markdown path, relative to the project root or absolute (for example a shared
  file outside the repository); it does not have to be named `ATMOS.md`. Atmos reads exactly that one path: it does
  not search parent folders or the home directory. If nothing exists at the path, the instructions are skipped
  silently (only a debug log). For the default of `file`, check the current docs; set it explicitly.
- **Written by the team.** Atmos never creates, generates or updates the file. If it is missing, nothing is created;
  the AI does not append "learnings" to it.
- **Sent as-is.** Atmos sends the whole file (under a "Project Instructions (ATMOS.md)" heading). The section names in
  the docs (Project Context, Common Commands, Stack Patterns, ...) are suggestions; any Markdown works, unknown headings
  are fine, and parsing never fails the load.
- **In `atmos ai chat`.** Chat reads the file once, when it starts; edits made while a chat runs are seen only by a new
  chat. Chat adds the instructions as a leading system message *after* the history window is applied, so
  `max_history_messages` and `max_history_tokens` never drop them, however long the conversation. For when `ask`,
  `exec` and `--ai` include the file, check the current docs.

**Instructions versus context sharing.** Both exist, for different needs, and the docs recommend enabling both:

| | Project instructions (ATMOS.md) | Context sharing (`send_context`) |
|---|---|---|
| Content | Small, high-level knowledge you write | Actual stack YAML files |
| Updated | Manually, by you | Read at request time |
| Purpose | Consistent behavior in every conversation | Deep analysis of specific configurations |
| Privacy risk | Low: you control the content | Higher: stack files may contain secrets |

**Prompt caching (`anthropic` and `bedrock`).** On requests that use tools (`ai.tools.enabled: true`), Atmos places
cache markers on the system prompt block and on the ATMOS.md block, controlled by `providers.<name>.cache.cache_system_prompt` and `cache.cache_project_instructions`.
Caching is on by default (a missing block or a block without `enabled` keeps it on; only `enabled: false` turns it
off). A marker caches everything up to and including its block, so with `cache_project_instructions: true` the system
prompt, which comes before ATMOS.md, is cached too even when `cache_system_prompt` is `false`. Keep ATMOS.md stable
during conversations to get the most cache hits. Other providers (OpenAI, Gemini, Grok, Azure) cache automatically and
ignore the `cache` block.

See [Instructions](/cli/configuration/ai/instructions), [Instructions vs. context
sharing](/cli/configuration/ai/instructions#instructions-vs-context-sharing) and [Token
caching](/cli/configuration/ai/providers#token-caching).

### 1.4 Sessions

**Opt-in.** `ai.sessions.enabled` defaults to `false`. With AI enabled but sessions off:

- `atmos ai sessions list|clean|export|import` fail with `sessions are not enabled in configuration. Set
  'ai.sessions.enabled: true'`;
- `atmos ai ask --session foo "..."` prints a warning that `--session "foo"` was ignored and answers without saving
  anything (no error, nothing kept in memory).

**Storage.** Sessions live in one local SQLite database, `sessions.db`, inside `ai.sessions.path` (default
`.atmos/sessions`; a relative path resolves from the project base path; the folder is created on first use). It holds
messages, AI responses and metadata (name, timestamps, provider, model). API keys and credentials are never stored.
Back up or restore by copying `sessions.db`. Conversations are stored locally, not kept by the provider. For
`max_sessions`, check the current docs.

**Naming and resuming.** `--session <name>` resumes the named session if it exists in the project and creates it
otherwise (an unknown name is not an error). One named session is shared by `atmos ai chat`, `ask` and `exec`, so a
conversation started with `exec` can be continued in `chat`. `atmos ai chat` without `--session` (sessions enabled)
starts a **new** session with an auto-generated name `session-YYYYMMDD-HHMMSS`; it does not reopen the latest one.

**Cleaning.** `atmos ai sessions clean` without `--older-than` deletes sessions older than 30 days.

| `--older-than` | Meaning |
|---|---|
| `24h`, `7d`, `2w` | Hours, days, weeks |
| `3m` | Three **months** (30 days each), not minutes |
| `0d` | Delete every session now |
| `-1d` | Error: negative durations are rejected |
| `1y`, `5x` | Error: only `h`, `d`, `w` and `m` are supported |

Age is measured from the session's **last update**, so a session created six months ago but used yesterday survives
`--older-than 30d`.

**Export.** `atmos ai sessions export <name> --output <file>` writes a checkpoint; `--output` is required (no stdout
mode). The format comes from `--format` (`json`, `yaml`, `markdown`) when given, otherwise from the file extension, and
an unknown extension falls back to JSON (`--output notes.txt` writes JSON). An explicit `--format` wins over the
extension. A Markdown export is for reading only: import reads only `.json`, `.yaml` and `.yml` checkpoints. Export warns
when a session has no recorded model or no messages, because that checkpoint will not import. For what `--context` adds
on export or import, check the current docs.

**Import.** `atmos ai sessions import <file>` uses the checkpoint's own session name unless `-n/--name` gives a new one.
If that name already exists in the project, import fails with `session ... already exists` unless you pass
`--overwrite`, which deletes the existing session and replaces it (histories are never merged or appended, and there is
no automatic renaming). Before creating anything, import validates the checkpoint: format version `1.0`, a session
name, provider and model, at least one message, and `statistics.message_count` equal to the number of messages. Deleting
messages from an exported JSON without fixing `statistics.message_count` makes the import fail.

**Auto-compact settings.** `ai.sessions.auto_compact.enabled: true` works only together with a message limit:
`trigger_threshold` (default `0.75`) is a fraction of `ai.max_history_messages`, so with `max_history_messages` unset
(`0`) compaction never triggers; token limits and the model's context window play no part. When it triggers, the oldest
`compact_ratio` (default `0.4`) of the messages are summarized and archived (replaced by a summary, not deleted), and
the last `preserve_recent` (default `10`) messages always stay verbatim. For the exact trigger count, the summary
method default and which commands compact, check the current docs.

See [Sessions configuration](/cli/configuration/ai/sessions), [atmos ai sessions](/cli/commands/ai/sessions),
[Session storage](/cli/configuration/ai/sessions#session-storage) and [Auto-compact
settings](/cli/configuration/ai/sessions#auto-compact-settings).

## 2. Using Atmos AI (20%)

### 2.1 `atmos ai ask`

```shell
atmos ai ask "Which stacks deploy the vpc component?"
atmos ai ask What does the eks component depend on      # several words are joined into one question
```

- **The question comes only from positional arguments.** At least one is required; several are joined with spaces.
  `ask` never reads standard input: `echo "..." | atmos ai ask` with no argument fails with a usage error before any
  provider call. Reading a prompt from stdin is an `exec` feature.
- **Flags:** `--include`, `--exclude`, `--no-auto-context`, `--no-tools`, `--mcp`, and `-s/--session`. There is no
  `--provider` (ask always uses `ai.default_provider`; `ATMOS_AI_PROVIDER` binds only exec's `--provider`), no
  `--format`, no `--timeout`, no `--prompt`, no `--tools`.
- **Streams.** The answer (rendered Markdown) goes to stdout; the spinner ("Thinking...", or "Running <tool>..." with
  `claude-code`), tool notices and approval prompts go to stderr. `atmos ai ask "..." > answer.md` captures only the
  answer.
- **Tools are off by default.** `ai.tools.enabled` defaults to `false`, so with an API provider ask answers without
  calling Atmos tools (it cannot look at your real stacks) until `ai.tools.enabled: true`. With tools enabled,
  `--no-tools` (env `ATMOS_AI_NO_TOOLS`) turns them off for one run; no flag turns tools on. If tool setup fails for a
  reason other than an invalid `ai.tools.mode`, ask logs a warning and answers without tools.
- **Follow-up prompt.** After an answer, ask offers "Follow up?" (a reply keeps the earlier questions and answers as
  context) only when standard input is a terminal, standard output is a terminal, and the process is not running in
  CI. It needs neither sessions nor `--session` nor tools. Piped or in a script, ask prints the answer and exits. An
  empty reply, Esc, Ctrl-D or Ctrl-C ends the conversation.
- **Questions from Claude Code.** When `claude-code` asks *you* a question (a selection list with options and
  "Other..."), that is not a tool permission: `ai.tools.mode`, `allowed` and `blocked` do not apply to it. Without a
  terminal (CI), the AI is told that nobody can answer and continues with reasonable assumptions instead of failing.
- **Empty answers fail.** When the provider returns an empty answer, ask fails with an error (exit 1) instead of
  printing a blank line. With `claude-code` this usually means Claude hit its turn limit; the error's hint says to raise
  `ai.providers.claude-code.max_turns`. Atmos does not retry by itself.

See [atmos ai ask](/cli/commands/ai/ask), [Follow-up questions](/cli/commands/ai/ask#follow-up-questions),
[Questions from the AI](/cli/commands/ai/ask#questions-from-the-ai) and [AI commands](/cli/commands/ai/usage).

### 2.2 `atmos ai chat`

`atmos ai chat` opens a full-screen terminal UI. It takes **no positional arguments** (`atmos ai chat "what stacks?"`
fails with `unknown command ... for "atmos ai chat"`); questions are typed inside the UI. It accepts exactly two command
flags: `--session <name>` (env `ATMOS_AI_SESSION`; no `-s` shorthand on chat) and `--mcp <servers>` (env
`ATMOS_AI_MCP`). `--no-tools`, `--provider` and `--format` are unknown flags for chat: tools follow
`ai.tools.enabled`, the provider is `ai.default_provider` (or switched in the UI), and formats are an exec feature.

**Keys worth knowing:**

| Key | Action |
|---|---|
| Up / Down | Recall messages you sent before, like shell history |
| Ctrl+A | Skill picker |
| Ctrl+P | Provider picker |
| Ctrl+L | Session picker (sessions enabled) |
| Ctrl+N | New session |
| Ctrl+C | Quit |

**Message history (Up/Down).** Up starts with the most recent message you sent, Down moves forward, moving Down past
the newest entry restores the text you had typed but not sent, and sending a message resets the navigation. When a
session is resumed, its earlier user messages are part of this history. Up/Down do not scroll the conversation.

**Skills in chat** (with `ai.tools.enabled: true`; for chat without tools, check the current docs). Chat needs no skill: with no installed skill and no inline `ai.skills` entry, it still starts with
a built-in general-purpose fallback prompt; installing skills is optional and never happens automatically, and
`ai.default_skill` is not required. Choosing another skill in the picker (listed alphabetically by name; Esc or q
cancels) takes effect on the next message without restarting: the selected skill's system prompt **replaces** the one
used so far, the conversation on screen continues, and a "Switched to skill: ..." notice appears. The docs use this to
move one conversation through phases, for example analyze with `atmos-stacks`, then refactor with `atmos-components`.
For whether resuming with `--session` restores a session's skill, check the current docs.

**Session picker (Ctrl+L).** Enter switches to the selected session, `r` renames it inline, Esc or q returns to the
current chat, and `d` deletes it only after a y/N confirmation. Deletion is permanent: the whole conversation history is
removed and cannot be restored. For provider switching details (what history the new provider sees, which providers
the picker lists), newline keys and exit words, check the current docs.

See [atmos ai chat](/cli/commands/ai/chat), [Keyboard shortcuts](/cli/commands/ai/chat#keyboard-shortcuts), [Session
picker](/cli/configuration/ai/sessions#session-picker-ctrll) and [Using skills in the
TUI](/cli/configuration/ai/skills#using-skills-in-the-tui).

### 2.3 `atmos ai exec`

`atmos ai exec` is the command built for scripts and CI: no interactive UI, structured output, exit status for
failures.

**The prompt.** Exactly one positional argument (quote it), or standard input when no argument is given:

```shell
atmos ai exec "List stacks that deploy rds"
echo "Summarize the prod stack" | atmos ai exec --format json
atmos ai exec --format markdown < review-prompt.txt
```

Several unquoted words fail (`accepts at most 1 arg(s), received 3`). There is no `--prompt` flag and no
`ATMOS_AI_PROMPT` variable. With neither argument nor stdin data, exec fails with `prompt is required: specify prompt
as argument or pipe via stdin` (exit 1).

**Flags and environment variables:**

| Flag | Env | Notes |
|---|---|---|
| `-f, --format` | `ATMOS_AI_FORMAT` | `text` (default), `json`, `markdown`; anything else (for example `yaml`) is an input error, never a fallback |
| `-o, --output` | `ATMOS_AI_OUTPUT` | Write the result to a file instead of stdout |
| `-p, --provider` | `ATMOS_AI_PROVIDER` | Override the provider for this run (exec only) |
| `--context` | `ATMOS_AI_CONTEXT` | Prepend stack context (default off) |
| `--no-tools` | `ATMOS_AI_NO_TOOLS` | No tools this run |
| `--mcp` | `ATMOS_AI_MCP` | MCP servers to use, skips routing (5.3) |
| `-s, --session` | `ATMOS_AI_SESSION` | Named session |
| `--include`, `--exclude`, `--no-auto-context` | `ATMOS_AI_INCLUDE`, `_EXCLUDE`, `_NO_AUTO_CONTEXT` | Shape gathered context |

**Context.** exec prepends stack context only with `--context`. It ignores `ai.send_context`, which only `atmos ai ask`
reads, and `--context` does not exist on ask.

**JSON output.** Every document from `--format json` has `success`, `response`, `tokens` (an object with `prompt`,
`completion` and `total`, present even when zero) and `metadata` (`model`, `provider`, `duration_ms`, `timestamp`,
`tools_enabled`; `session_id` and `stop_reason` only when set). `tool_calls` appears only when a tool ran and `error`
only when `success` is `false`. There is no `exit_code` key: the exit status is the process exit code.

```json
{
  "success": true,
  "response": "Three stacks deploy rds: ...",
  "tokens": {"prompt": 2210, "completion": 312, "total": 2522, "cached": 1800},
  "metadata": {"provider": "anthropic", "model": "claude-sonnet-4-6", "duration_ms": 4120,
               "timestamp": "2026-12-01T09:00:00Z", "tools_enabled": true}
}
```

`tokens.prompt` counts every input token, including cache reads and writes; `tokens.cached` (reads) and
`tokens.cache_creation` (writes) are parts of `tokens.prompt`, not additions to it, and both are left out when zero.

**Failures.** When a run reaches execution and fails, exec writes a JSON document with `"success": false` and an `error`
object (`message`, `type`, for example `ai_error`), then exits nonzero. Failures **before** execution - `ai.enabled` off,
an invalid `--format`, a missing prompt, an AI client that cannot be built (for example no API key) - print no JSON at
all: only an error on stderr and exit 1. Scripts must check the exit status before parsing stdout. For the exit code of
tool errors, check the current docs.

**Text and Markdown.** `text` prints only the response (on a failed run, `Error: <message>`). `markdown` prints the
response and, only when tools ran, a `---` separator and a `## Tool Executions (N)` list with each tool's status mark,
name and duration in ms (plus the error for failed calls); a failed run gets an `# Error` heading. Token counts are only
in JSON.

**`--output`.** The format still comes only from `--format`, never from the file name: `--output report.json` without
`--format json` writes plain text. The file is created or truncated after the AI run, and a run that fails during
execution still writes its error document there before exec exits nonzero.

See [atmos ai exec](/cli/commands/ai/exec), [Output formats](/cli/commands/ai/exec#output-formats), [JSON
format](/cli/commands/ai/exec#json-format) and [CI/CD integration](/cli/commands/ai/exec#cicd-integration).

### 2.4 The global `--ai` and `--skill` flags

Add `--ai` to any Atmos command to get an AI analysis of its output; add `--skill` for domain expertise.

```shell
atmos validate stacks --ai
atmos terraform plan rds -s prod --ai --skill atmos-terraform,atmos-stacks
ATMOS_AI=true ATMOS_SKILL=atmos-terraform atmos describe affected
```

- **Needs `ai.enabled: true`.** With AI disabled, a command with `--ai` fails **before it runs**: no command output,
  `AI features are not enabled` with a hint, exit 1. `--ai` does not turn AI on, and an exported key does not help.
  Help requests (`--help`, `-h`, `help`) with `--ai` still print help.
- **`--skill` requires `--ai`.** `--skill` alone, or with `--ai=false`, fails before the command runs with `--skill flag
  requires --ai`. The same check applies to `ATMOS_SKILL` without `--ai`/`ATMOS_AI`, so a CI job that exports only
  `ATMOS_SKILL` breaks every non-help Atmos command.
- **Every skill name must exist** (installed, project or inline `ai.skills`). One unknown name fails the command before
  it runs with `AI skill not found`, listing all missing names, with a hint (the available skills, or `atmos ai skill
  install` when none is installed). Nothing is downloaded automatically.
- **Several skills.** `--skill a,b` equals `--skill a --skill b`: every value of every `--skill` flag is split on commas
  and collected. Each skill's system prompt is loaded, and the prompts are joined in the order given and placed
  **before** the analysis system prompt.
- **Precedence.** The last `--ai` / `--ai=<bool>` on the command line counts, and `ATMOS_AI` is read only when no `--ai`
  flag is present, so `--ai=false` beats `ATMOS_AI=true`. Any `--skill` flag replaces `ATMOS_SKILL` completely (no
  merge). Flags after `--` are not scanned.
- **What is analyzed.** The command output still appears live (it is teed). The analysis prompt contains the captured
  stdout and stderr (with the formatted error when the command failed), sharing a budget of about 50,000 characters
  minus the skill prompts, split in half when both streams are present and truncated with "... (output truncated)".
  It does not contain the arguments after `--`, stack files selected by `send_context`, or results of tool calls: the
  analysis is one plain request with no tools. The analysis is printed on stderr.
- **When it runs.** A command that succeeds and writes nothing (or only whitespace) is not analyzed and no provider call
  is made. A command that fails is always analyzed, even with no output, and the prompt asks for an explanation and fix
  steps.
- **Exit status is unchanged.** On failure Atmos prints the error, then the analysis, and exits with the command's own
  exit code. If the analysis itself fails after a successful command, the failure is only logged and the command still
  exits 0. `--ai` is ignored for `atmos ai ...` subcommands. For the analysis timeout, check the current docs.

See [Global flags](/cli/global-flags), [AI-powered analysis examples](/cli/global-flags#ai-powered-analysis-examples),
[AI-powered command analysis](/ai#ai-powered-command-analysis) and [AI commands](/cli/commands/ai/usage).

### 2.5 Atmos AI and MCP from automation

The automation functions `atmos.ai(...)` and `atmos.mcp(...)` run `atmos ai` and `atmos mcp` through the current
Atmos executable: `atmos.ai("ask", "Which components exist?")` runs `atmos ai ask "Which components exist?"`.

- **Not query wrappers.** Unlike `atmos.list`, `atmos.describe`, `atmos.config("get", ...)` and the stack getters,
  they do not switch to captured output or add `--format json`. They default to `output = "stream"` (shown live **and**
  captured). A script that parses exec results passes `flags = {"format": "json"}` itself and reads `result.data` or
  `json.decode(result.stdout)`; add `output = "capture"` to keep it off the screen (capture alone adds no format).
- **`check = True` by default.** A nonzero exit raises an error that names the command and exit code and ends the
  script. Pass `check = False` to get the result back and branch on `result.exit_code` (with `stdout`, `stderr` and
  `data`).
- **Flag translation.** `True` emits the bare flag (`--no-tools`), `False` emits `--flag=false`, strings and integers
  emit `--flag=value`, and a list repeats the flag once per element (`{"mcp": ["aws-iam", "aws-billing"]}` emits
  `--mcp=aws-iam --mcp=aws-billing`; a list is never comma-joined, pass one string for that). Keys are processed in
  sorted order, a registered shorthand maps to its long form for the selected subcommand (`{"f": "json"}` on `exec`
  emits `--format=json`), and two keys that resolve to the same flag (`{"f": "json", "format": "text"}`) raise an
  argument error before the command runs.
- **Which subcommands suit scripts.** `atmos.ai("exec", ...)` is built for scripts, `ask` also works and returns text,
  and `chat` needs a terminal. `atmos.mcp("start")` runs the server until it is stopped, so the script waits at that
  call; `list`, `status`, `tools` and `test` finish on their own.

```python
result = atmos.ai("exec", "List stacks with drift", flags = {"format": "json"}, output = "capture", check = False)
if result.exit_code != 0:
    fail("AI run failed:\n" + result.stderr)
report = json.decode(result.stdout)
```

See [atmos.ai](/functions/automation/atmos.ai), [atmos.mcp](/functions/automation/atmos.mcp) and [Flag
translation](/functions/automation/atmos.run#flag-translation).

## 3. Tools, permissions and safety (15%)

### 3.1 The tools the AI can call

When Atmos runs the tool loop (API providers in `atmos ai ask`, `chat` and `exec`, with `ai.tools.enabled: true`), the
AI can call Atmos tools. The same tool set is served by the Atmos MCP server (4.2). Tools fall into groups:

| Group | Examples | Default approval |
|---|---|---|
| Inspect | `atmos_describe_component`, `atmos_list_stacks`, `atmos_list_components`, `atmos_list_values`, `atmos_describe_dependents`, `describe_affected`, `atmos_describe_workflows` | Read-only, no prompt |
| Validate | `atmos_validate_stacks`, `atmos_validate_schema`, `atmos_validate_component`, `atmos_validate_file` | Read-only, no prompt |
| Read files | `read_file`, `read_stack_file`, `read_component_file`, `list_component_files`, `search_files` | Read-only, no prompt |
| Edit configuration | `atmos_config_set`, `atmos_stack_config_set`, `atmos_vendor_config_set`, `atmos_terraform_component_hcl_edit`, `edit_file`, `write_stack_file`, `write_component_file`, `atmos_toolchain_add` | Requires confirmation |
| Execute | `execute_bash_command` | Requires confirmation |
| External | `web_search` | Requires confirmation |
| Identity and secrets | `atmos_auth_whoami`, `atmos_auth_list`, `atmos_secret_list` | Read-only, no prompt |

Under the default mode, tools that write files, run shell commands or reach outside the machine ask for confirmation,
for example `atmos_config_set` (writes the active `atmos.yaml`), `atmos_toolchain_add` (writes `.tool-versions`) and `web_search`
(an external HTTP request). Read-only tools such as `atmos_validate_schema`, `atmos_auth_whoami` and `atmos_list_values`
run without a prompt; validation tools never fix files.

**Picking the right editing tool:**

| Task | Tool | Not |
|---|---|---|
| Change a component's variable in the manifest that defines it | `atmos_stack_config_set` (component-relative dot-path, provenance finds the defining file; read with `atmos_stack_config_get` / `_list`) | `atmos_config_set` edits `atmos.yaml`; `write_stack_file` rewrites a whole file at a path the model picks; `atmos_vendor_config_set` edits `vendor.yaml` |
| Edit a Terraform file structurally, keeping comments and formatting | `atmos_terraform_component_hcl_edit` (hcledit-style HCL address; read with `_hcl_get`) | `write_component_file` writes content, `edit_file` is a targeted text edit of any file |
| Report newer versions of vendored Git components without changing anything | `atmos_vendor_check_updates` | `atmos_vendor_update` writes the pins; `atmos_vendor_diff` diffs against a given ref; `atmos_vendor_config_list` lists setting paths |
| Validate one named YAML file against a named JSON Schema, with line numbers | `atmos_validate_file` (no LSP needed) | `atmos_validate_stacks` (all stacks), `atmos_validate_schema` (`atmos.yaml`, its fragments and configured schema mappings), `atmos_validate_component` (a component in a stack) |

**Running a command with no dedicated tool.** There is no `atmos_terraform_plan` tool. To run `atmos terraform plan
vpc -s prod`, the AI uses `execute_atmos_command` with the command **without** the `atmos` prefix (`command: "terraform
plan vpc -s prod"`). Its own description calls it a last resort for commands without a dedicated tool. It runs the same
Atmos binary that is serving the request (not another `atmos` on `PATH`), in the Atmos base path, and splits the
command on whitespace without a shell, so pipes, `&&` and quoted values with spaces do not work. For whether it prompts
per command, check the current docs.

**Path traversal protection** is enforced inside each file tool, so it applies in every mode (approving a call or
`yolo` does not lift it): `read_stack_file` and `write_stack_file` reach only files under the stacks base path,
`read_component_file` only under the base path of the requested component type, and `read_file`, `edit_file` and
`search_files` only under the Atmos base path. A path such as `../../.aws/credentials` is refused with an access-denied
error.

**Timeout.** Every AI tool call runs with a fixed 30-second timeout; a longer operation is cancelled, and the docs
advise running such operations manually. `ai.timeout_seconds` is the AI request timeout, and `max_tool_iterations`
counts tool rounds.

See [AI tools](/cli/configuration/ai/tools), [Available tools](/cli/configuration/ai/tools#available-tools) and [How
tool calling works](/cli/configuration/ai/tools#how-tool-calling-works).

### 3.2 Permission modes, allow and block lists, and confirmation

These rules apply to `atmos ai ask`, `chat` and `exec`. For how they apply over MCP, see 4.2.

```yaml
ai:
  tools:
    enabled: true
    mode: require_confirmation     # require_confirmation (default) | allow | yolo
    allowed: [atmos_describe_*, atmos_stack_config_*]
```

**`ai.tools.mode`** accepts only `require_confirmation` (the default, called "Prompt" in the docs), `allow` and `yolo`.

| Mode | Behavior |
|---|---|
| `require_confirmation` | Prompts for each tool call that needs approval |
| `allow` | Never prompts |
| `yolo` | Never prompts and skips the permission checks; for isolated CI runners only |

`mode: prompt` is not valid: `atmos validate schema` fails with `ai.tools.mode must be one of the following: "",
"require_confirmation", "allow", "yolo"`, `atmos validate stacks` still passes, and `atmos ai chat/ask/exec` stop with
an invalid-mode error (no fallback). There is no configurable `deny` mode. When `mode` is set it takes precedence over
the deprecated booleans `yolo_mode` and `require_confirmation`. With `mode` unset, the mode is `require_confirmation`.

**`allowed` has two jobs.** A non-empty `allowed` list is a **registration filter**: only tools whose names match a
pattern are registered, and the others do not exist for the session (the AI cannot call them). It is also an
**auto-approve list**: the listed tools run without a prompt. An empty or unset list registers every tool. With the
config above:

- `read_file` and `execute_bash_command` are not registered at all;
- `atmos_stack_config_set` runs without a prompt, although it normally needs confirmation;
- `atmos_config_set` does not match, so it is not registered (it does not "stay and prompt");
- an "Always allow" saved earlier for `read_file` does not bring it back: saved decisions only skip prompts for tools
  that are registered.

A trailing `*` matches by name prefix (`atmos_describe_*`). Use trailing wildcards; for other wildcard forms, check the
current docs.

**`restricted` and `blocked`** are the other two lists. A tool listed in both `allowed` and `restricted` is
auto-approved, not prompted: `allowed` is checked before `restricted`. For how `blocked` and `restricted` apply to
read-only tools, and the priority of saved decisions against the lists, check the current docs.

**Old list names.** `allowed_tools`, `restricted_tools` and `blocked_tools` under `ai.tools` were renamed to `allowed`,
`restricted` and `blocked`. The old names are no longer read: a config that uses them loads without error and
`atmos validate schema` passes, but `describe config` shows only the new keys, so a `blocked_tools` list is silently
not applied. Unlike `yolo_mode`, they are not deprecated aliases.

**Which settings skip the prompt** for a tool that needs confirmation (API provider, no lists): `mode: allow` and
`mode: yolo`. Leaving `mode` unset prompts, listing the tool under `restricted` prompts, and listing it in
`ai.providers.claude-code.allowed_tools` does nothing for API providers (that list is passed only to the Claude Code
CLI).

**The prompt.** It offers **Allow once** (the default, so pressing Enter never saves a decision), **Always allow**,
**Deny once** (the model continues and can explain what it could not do) and **Always deny**. The two "Always" choices
are saved to `.atmos/ai.settings.local.json` (user-specific, gitignored by default), not to `ai.tools.allowed`;
deleting the file resets them. Ctrl-C at the prompt aborts the whole run.

**With the `claude-code` provider:**

- "Always allow" for Claude's `Bash` tool is saved for the **exact command**, for example `Bash(atmos list stacks)`:
  `atmos list stacks` no longer prompts, `atmos describe stacks` still does. Claude's file, search and web tools are
  scoped to the request's path, pattern or URL (for example `Read(/repo/go.mod)`). Atmos's own tools and requests
  without a specifier, including MCP tools, are remembered by bare tool name and cover later calls with other
  arguments.
- When a tool request needs approval and no terminal is available (CI, piped stdin, no TTY), `atmos ai ask` fails with
  an error instead of waiting; the error suggests running in a terminal, `ai.tools.mode: allow` (or `yolo` in an
  isolated runner), or listing the tool in `ai.providers.claude-code.allowed_tools`. There is no `--yes` flag on ask.
  The docs recommend a narrow `allowed` list with `mode: allow` over `yolo` for unattended pipelines. For the same
  situation with API providers, check the current docs.
- Configuring `mcp.servers` no longer approves Claude Code's tools implicitly. Atmos used to start Claude with
  `--dangerously-skip-permissions` when MCP servers were configured; now `atmos ai chat`, `ask` and `exec` attach
  Atmos's approver, so MCP tool calls and the built-in tool calls Claude asks permission for (for example `Bash`,
  `Edit`) go through the Atmos permission system and prompt unless allowed. Unattended jobs may need an explicit policy
  (`ai.tools.mode: allow`, or tools pre-approved in `ai.providers.claude-code.allowed_tools`).
- Claude's own native approvals and requests preapproved by the provider (including `allowed_tools`) never reach
  Atmos's permission checker, so no `ai.tools` setting restricts them. `ai.tools.enabled`, `ai.tools.allowed` and
  `--no-tools` control only Atmos's registered tool set; they do not disable Claude's native tools. Restrict those with
  Claude Code's own permission configuration.

See [Permission modes](/cli/configuration/ai/tools#permission-modes), [Tool settings](/cli/configuration/ai/tools#tool-settings),
[Permission prompts](/cli/configuration/ai/tools#permission-prompts), [Command-scoped approvals for
Bash](/cli/configuration/ai/tools#command-scoped-approvals-for-bash) and [Claude Code tool
approval](/cli/configuration/ai/providers#claude-code-tool-approval).

### 3.3 What reaches the AI provider, and masking

**Metadata first.** With default settings, a question sends only metadata: the tool definitions (names, parameters,
descriptions) and the question. No infrastructure data leaves the machine until the AI calls a tool; the tool runs
locally and only its output is sent back. The provider never gets direct access to the repository.

**`ai.send_context`** defaults to `false`: `atmos ai ask` then attaches no stack files and the AI sees project data only
through tool calls. With `send_context: true`, ask gathers stack configuration (1.1) and puts it in front of the
question. `--include` patterns only shape that gathered context; they attach nothing while `send_context` is off, and
`max_context_files` only limits what is sent. Stack files can contain secrets, so keep secrets out of them (use
[secrets management](/cli/configuration/secrets)). For whether Atmos prompts before sending context, check the current
docs.

**Resumed sessions are resent.** Saved sessions stay on the machine and are sent nowhere while stored, but resuming one
(for example `atmos ai ask --session prod-review "..."`) sends the stored history to the provider again as context.
Anything sensitive discussed earlier (account IDs, infrastructure details) reaches the provider again on every resumed
turn; the provider does not "remember" earlier turns for you.

**Choosing a provider for sensitive data.**

| Option | Where data goes |
|---|---|
| `ollama` | Stays on your machine (local processing, works offline) |
| `bedrock`, `azureopenai` | Stays in your AWS or Azure account and region (IAM roles or managed identities, private endpoints, audit logging) |
| `anthropic`, `openai`, `gemini`, `grok` and other cloud APIs | Sent to the provider |

**Secrets the AI can see.** `atmos_secret_list` returns metadata only: the declared secrets and their initialization
status. It never authenticates, never contacts a remote backend and never decrypts; local SOPS secrets report a real
status, remote-store secrets report unknown. It is read-only.

**API keys.** Follow the docs' guidance: keep keys out of version control and reference them from the environment
(`api_key: !env ANTHROPIC_API_KEY`); rotate keys and set spending limits and usage monitoring in the provider's
dashboard. A key committed in a profile file is still committed; ATMOS.md is content sent to the provider, not a
credential store; `.atmos/ai.settings.local.json` holds only tool decisions. For using a key environment variable
without an `api_key` entry, check the current docs.

**Masking.** The value of `ANTHROPIC_API_KEY` is registered with Atmos's masker automatically (as are `AWS_*`,
`GITHUB_TOKEN`, `GH_TOKEN`, `GITLAB_TOKEN`, `CI_JOB_TOKEN`, `DATADOG_API_KEY`, `DD_API_KEY`), so `api_key: !env
ANTHROPIC_API_KEY` is masked in any Atmos output such as `describe config`, even when the value matches no secret
pattern. A literal `api_key` in `atmos.yaml` that matches no pattern is printed as is. `--mask=false` turns masking off.

**Web search.** The `web_search` tool sends the query to an external service: DuckDuckGo by default, Google Custom
Search only when both `ai.web_search.google_api_key` and `google_cse_id` are set. It is off by default (calls fail until
`ai.web_search.enabled: true`) and requires confirmation. `google_base_url` must use `https://` (a loopback host such as
`localhost` is the exception) because the key travels in the query string; a cleartext URL to another host makes the
search fail, with no fallback to DuckDuckGo.

See [What gets sent to the AI provider](/cli/configuration/ai/tools#what-gets-sent-to-the-ai-provider), [Privacy and
security](/cli/configuration/ai/providers#privacy-and-security), [Security best
practices](/cli/configuration/ai#security-best-practices), [Web search](/cli/configuration/ai#web-search) and
[Masking](/cli/configuration/settings/mask).

## 4. Atmos as an MCP server (20%)

### 4.1 `atmos mcp start` and transports

**Opt-in.** The MCP server is off until `mcp.enabled: true` (unset means `false`). `ai.enabled: true` alone does not turn
it on, and configuring `mcp.servers` (the client side) does not either. The docs give the reason: enabling AI chat must
not inadvertently expose an MCP endpoint. Until then, `atmos mcp start` fails with `MCP server is not enabled` (hint:
`atmos config set mcp.enabled true`). For which `ai` settings the server also needs, check the current docs.

```yaml
mcp:
  enabled: true
```

**Transports are chosen with flags only.**

| Flag | Default | Notes |
|---|---|---|
| `--transport` | `stdio` | `stdio` or `http` |
| `--host` | `localhost` | Only with `--transport http` |
| `--port` | `8080` | Only with `--transport http` |

`atmos mcp start --transport http` with no other flags listens on `localhost:8080`. The `mcp` section has only
`enabled`, `servers` and `routing`: an `mcp.transport: http` or `mcp.port: 3000` key is silently dropped (not in
`describe config`), `validate schema` still passes, and the server still starts on stdio. There is no
`ATMOS_MCP_TRANSPORT` variable.

**stdio** (default): the AI client spawns `atmos mcp start` as its own subprocess and talks over stdin/stdout. It opens
no network port, so it needs no firewall, proxy or extra security. It is one client per process; several clients
cannot share one stdio server.

**http** (Streamable HTTP): the MCP endpoint is the root path `/` (POST, GET and DELETE on `/`), and `GET /health`
returns `{"status":"healthy"}`. Point a client at `http://localhost:8080`, for example `claude mcp add --transport http
atmos http://localhost:8080`. There is no `/mcp` or `/sse` path. The docs map remote access, shared servers and CI to
`http`.

**Securing http.** The server has no built-in authentication or encryption and no token flag (`atmos mcp start` has
only `--transport`, `--host` and `--port`). When it must be reachable beyond one machine, put a reverse proxy (nginx or
Caddy) with TLS and authentication in front, or keep it bound to `localhost` and reach it through an SSH tunnel
(`ssh -L 8080:localhost:8080 user@server`). `--host 0.0.0.0` listens on all interfaces.

**In a container**, start it with `--transport http --host 0.0.0.0` (the docs' Dockerfile uses `atmos mcp start
--transport http --host 0.0.0.0 --port 8080` with `EXPOSE 8080` and `docker run -p 8080:8080`): the default `localhost`
bind is not reachable through Docker port mapping, and Docker's port mapping then controls external access.

**Startup loads only the base configuration.** Stack manifests are loaded lazily by the stack tools, so the server
starts before any stacks exist or while stack imports are broken; the error appears only when a stack tool is called.
`atmos mcp start` takes no arguments and no `--stack`.

**Enable it for one profile only.** With `mcp.enabled: true` only in `profiles/assistant/atmos.yaml`, the base config
has no `mcp.enabled`, and the profile turns it on. The AI client starts the server with that profile, for example
`"env": {"ATMOS_PROFILE": "assistant"}` in its server entry (or `--profile=assistant` in `args`), and other commands
stay unaffected. `ATMOS_PROFILE` is a global setting that `atmos mcp start` honors like every command.

See [atmos mcp start](/cli/commands/mcp/start), [MCP server integration](/ai/mcp-server), [MCP
configuration](/cli/configuration/mcp) and [Security considerations](/ai/mcp-server#security-considerations).

### 4.2 The tools the MCP server exposes

**The full Atmos tool set.** `atmos mcp start` registers tools through the same factory as `atmos ai chat`, so it
exposes the whole Atmos AI tool set, including write and execution tools such as `write_stack_file`, `edit_file`,
`atmos_config_set`, `execute_atmos_command` and `execute_bash_command`, not only the short sample list on the MCP
Server page. There is no `--allow-write` flag.

**What shapes `tools/list`:**

- A non-empty `ai.tools.allowed` list shrinks it: only matching tools are registered, the rest do not exist for the
  session. An empty or unset list exposes every tool. This is how to expose, for example, only read tools.
- stdio and http serve the same tool set (the registry is built before the transport is chosen).
- The tools of external servers in `mcp.servers` are **not** re-exported by `atmos mcp start`; external servers are
  bridged only into `atmos ai chat`, `ask` and `exec`.
- Agent skills are knowledge files, not MCP tools: installing skills adds nothing to the list.

For whether `blocked`, `restricted` and `mode` are enforced on MCP tool calls, check the current docs.

**Configured in `ai.tools`.** Tool access for the MCP server lives in the `ai.tools` section, shared with `atmos ai`.
There is no `mcp.tools` section: an `mcp.tools.allowed` list is silently dropped (`describe config --query .mcp` shows
only `enabled`), restricts nothing, and produces no warning.

**Tool names.** Patterns match exact tool names, and many tools have no `atmos_` prefix: `read_file`,
`read_stack_file`, `read_component_file`, `search_files`, `list_component_files`, `describe_affected`,
`get_template_context`, `edit_file`, `write_stack_file`, `execute_atmos_command`, `execute_bash_command` and
`web_search`. So `ai.tools.allowed: ["atmos_*"]` keeps `atmos_list_stacks` and `atmos_describe_component` but removes
all of those (`atmos_*` is a prefix match and does not match `describe_affected`). MCP serves each tool under its own
name, with no added prefix.

**Which tool answers what:**

| Question | Tool | Parameters |
|---|---|---|
| What changed in this branch and which components does it touch? | `describe_affected` | Optional `ref` (default `main`, e.g. `origin/main`, `HEAD~1`) and `verbose`; no component or stack. A repo whose base branch is not `main` passes `ref` |
| Which components break if I change `vpc` in `prod-use1`? | `atmos_describe_dependents` | Required `component` **and** `stack`; optional `include_settings` |
| What is `region` for `vpc` in every stack? | `atmos_list_values` | Required `component`; optional stack glob (default all stacks) and YQ `query` such as `.vars` |
| Which components exist? | `atmos_list_components` | Unique component names (deduplicated by name and type) |

**Auth tools are inspection-only.** `atmos_auth_list` lists the configured providers and identities and how identities
chain; `atmos_auth_whoami` shows the active (or a named) identity and its credential status from cached credentials or
non-interactive chain resolution. Neither starts an interactive login (SSO prompt or browser flow) or returns raw
credential material (no access keys or session tokens), and there is no login tool: the user logs in with `atmos auth
login` in a terminal.

**`execute_atmos_command`** runs the same Atmos binary that serves MCP, with the base path as working directory, and no
shell (3.1).

**Tools only.** The server publishes MCP tools (name, description, a JSON input schema built from the tool's typed
parameters, with the required ones listed) and no MCP resources or prompts; stack files are read through tools such as
`read_stack_file`.

**Tool errors.** When a tool fails (bad parameters, a denied path, a failing command), the server returns a normal tool
result marked `isError: true` whose text carries the output and an `Error: ...` line. It does not drop the connection or
return a protocol error, so the client can show the message and keep using the server. A non-zero exit of
`execute_atmos_command` is reported as an error result, and malformed JSON arguments give an isError "Failed to parse
arguments" result.

See [Available tools](/ai/mcp-server#available-tools), [MCP server configuration](/cli/configuration/mcp#mcp-server-configuration),
[MCP server note](/cli/configuration/ai/tools#mcp-server-note) and [AI tools](/cli/configuration/ai/tools).

### 4.3 Connecting AI clients and editors

**Client file formats.**

| Client | Project file | Servers key |
|---|---|---|
| Claude Code | `.mcp.json` at the project root (commit it to share); user scope `~/.claude.json` | `mcpServers` |
| VS Code | `.vscode/mcp.json` | `servers` (the docs example adds `"type": "stdio"` and `"cwd": "${workspaceFolder}"`) |
| Cursor, Windsurf, Claude Desktop | Their own config files | `mcpServers` |
| Zed / opencode | Their own config files | `context_servers` / `mcp` |

```json
{
  "mcpServers": {
    "atmos": {"command": "atmos", "args": ["mcp", "start"]}
  }
}
```

The Claude Code CLI form is `claude mcp add --transport stdio atmos -- atmos mcp start` (add `--scope project` to write
the project `.mcp.json`). `.claude/` is only a detection signal folder, not the config file.

**`atmos mcp install`** writes entries into AI client config files. It installs only the servers declared under
`mcp.servers` (all of them, or the names given as arguments); a name that is not in `mcp.servers` fails with `MCP server
is not configured`. Having `mcp.enabled: true` does not by itself add an entry for Atmos's own server: Atmos must be
listed in `mcp.servers` (the built-in `self` preset writes `mcp.servers.atmos` running `atmos mcp start`, 5.1). With
nothing configured, an interactive run offers to add the `self` server and a non-interactive run only prints a hint.
`install` reads `atmos.yaml` and writes only client files (only the interactive `self` offer writes to `mcp.servers`).

**Supported clients** (`--client`, repeatable): `claude-code`, `cursor`, `vscode`, `codex`, `gemini`, `claude-desktop`,
`windsurf`, `cline`, `cline-cli`, `zed`, `opencode`, `goose`, `copilot-cli`, `antigravity`, `mcporter`.

**Which clients.** Without `--client` (or `--all-clients`), install targets only clients it detects in the project: an
existing config file or a signal folder such as `.claude/`, `.cursor/`, `.vscode/`, `.gemini/`, `.codex/` or `.zed/`
(files and folders, not binaries on `PATH`). An interactive run shows a picker with the detected clients pre-selected.
A non-interactive run that detects nothing writes nothing and warns, suggesting `--client <client>`; it never falls
back to all clients. For `--all-clients` with project scope, check the current docs.

**Scope.** `install` and `uninstall` default to `--scope project`; `-g/--global` is an alias for `--scope user` (the
user's own client config, not a system-wide one). With neither flag, an interactive terminal prompts for the scope,
while `--yes`, a non-TTY session or CI uses `project` without asking.

- Claude Desktop (like Windsurf, Cline, Cline CLI, Antigravity and Copilot CLI) supports only user scope:
  `atmos mcp install --client claude-desktop` at project scope fails with `only supports user-scope (global) installs;
  use --scope user`, and `--global` writes the app's own user-level `claude_desktop_config.json` in the home directory.
  Claude Desktop does not read a project `.mcp.json`.
- At `--scope user`, Atmos adds the absolute project base path as `cwd` to every **stdio** entry that has none (an
  existing `cwd` is kept, HTTP entries are unchanged), because a user-level config is not stored with the project and
  the spawned `atmos mcp start` must still find the right `atmos.yaml`. Project-scope entries get no added `cwd`.

**Re-running install** when a client already has an entry with the same name:

| Situation | Result |
|---|---|
| Identical entry | "Already configured"; nothing written or asked |
| Different entry, `--force` | Overwritten without a prompt ("Updated") |
| Different entry, `--yes` | Not overwritten ("Skipped"); `--yes` only skips prompts |
| `--dry-run` | No file written; "Would add" / "Would update" |

A different entry is replaced or skipped as a whole, never merged field by field. `--gitignore` adds generated project
config files to `.gitignore` (project scope only, not in dry-run).

**`atmos mcp uninstall`** removes entries from client config files only; it never edits `atmos.yaml`, and a config file
left empty stays in place. With no names it removes the servers currently declared in `mcp.servers`, so after deleting
a server from `atmos.yaml`, name it explicitly (`atmos mcp uninstall old-server`); explicit names are removed even when
they are no longer configured.

**Skills for other assistants.** To give non-Claude assistants (Cursor, Windsurf, GitHub Copilot, Gemini CLI, Codex) the
Atmos agent skills without cloning the Atmos repository, the docs vendor them: a `vendor.yaml` source
`github.com/cloudposse/atmos.git//agent-skills?ref={{.Version}}` with target `agent-skills`, then `atmos vendor pull
--component agent-skills` (rerun to update) and point the tool at `agent-skills/AGENTS.md`. Those tools have no
third-party marketplace support. For Claude Code, the recommended path is the plugin marketplace. `atmos mcp install`
writes MCP server entries only, never skills.

See [Client setup](/ai/mcp-server#client-setup), [atmos mcp install](/cli/commands/mcp/install), [atmos mcp
uninstall](/cli/commands/mcp/uninstall), [AI assistants](/projects/setup-editor/ai-assistants) and [Claude Code
integration](/ai/claude-code-integration).

### 4.4 Troubleshooting Atmos AI and the MCP server

**"MCP server is not enabled" although the project enables it.** The server finds `atmos.yaml` from its own working
directory, like any Atmos command. A client that launches `atmos mcp start` from another directory loads no project
config (Atmos does not search your home directory for it), so `mcp.enabled` is unset. Fix it with the entry's `cwd` set
to the folder that contains `atmos.yaml`, `--chdir`/`-C <dir>` in `args`, or `ATMOS_CLI_CONFIG_PATH`.

**"experimental command is disabled".** `atmos mcp` commands are experimental. With `settings.experimental: disable` (or
`ATMOS_EXPERIMENTAL=disable`), `atmos mcp start` exits with that error even when `mcp.enabled: true`, and `error` mode
also exits with an error; `--help` still works. Use `warn`, `warn-daily` (the default) or `silence` (runs the command
without notice). The environment variable overrides the file. `atmos ai` and `atmos lsp` are gated the same way.

**"command not found" in a desktop client.** Put the full path of the binary in the entry's `command` (find it with
`which atmos`, for example `/usr/local/bin/atmos`, or `/opt/homebrew/bin/atmos` for Homebrew on Apple Silicon), then
fully quit and reopen the client. Adding `atmos` to `args`, setting `ATMOS_BASE_PATH` or re-running `atmos mcp install
--force` does not fix the client's `PATH`.

**After `atmos mcp install` reports "Added":**

| Client | What to do |
|---|---|
| Cursor | The server is added but toggled off; switch it on in Settings, MCP |
| Claude Code | Reads MCP config at startup; start a fresh session |
| Claude Desktop, Windsurf | Restart the app |
| Codex, Gemini CLI | Read config when a session starts; start a new session |
| Zed | Watches its settings file and restarts the context server on save |

**Which tools did the server register?** Start it with debug logging, `ATMOS_LOGS_LEVEL=Debug atmos mcp start` (or
`--logs-level=Debug`): it logs `Registering MCP tool: <name>` per tool and `Registered N MCP tools`. Logs go to stderr by
default (`--logs-file` default `/dev/stderr`). The server reads `atmos.yaml` once at startup and registers tools once,
so after a config change (for example a new `ai.tools.allowed`) the client must restart the server.

**Claude Code subagents.** A subagent references MCP tools as `mcp__<server-name>__<tool-name>`, where `<server-name>` is
the key of the server entry in the client config. If the Atmos server is registered as `infra`, the subagent's `tools:`
list uses `mcp__infra__atmos_list_stacks`; a bare tool name, a dot separator or the wrong server key means the subagent
cannot use the tool. Restart the client after changing subagent or MCP configuration.

**Quick checks for Atmos AI:** `AI features are not enabled` means `ai.enabled` (1.1); `CLI provider binary not found`
means the CLI of an explicit `default_provider` is missing (1.2); `sessions are not enabled` means
`ai.sessions.enabled` (1.4); `exceeded maximum tool execution iterations` means `ai.max_tool_iterations` (1.1).

See [AI troubleshooting](/ai/troubleshooting), [MCP server troubleshooting](/ai/mcp-server#troubleshooting),
[Experimental features](/cli/configuration/settings/experimental) and [atmos mcp install](/cli/commands/mcp/install).

## 5. External MCP servers (15%)

### 5.1 `mcp.servers` and the built-in presets

`mcp.servers` lists external MCP servers that Atmos can start for `atmos ai`, install into AI clients, or export.

```yaml
mcp:
  servers:
    aws-docs:
      command: uvx
      args: ["awslabs.aws-documentation-mcp-server@latest"]
      description: "AWS documentation search"
      env:
        AWS_REGION: !env MCP_REGION us-west-2
    platform-tools:
      type: http
      url: https://mcp.internal.example.com/mcp
      headers:
        X-Team: platform
```

**Transports.** `stdio` (Atmos spawns `command` with `args` and talks over stdin/stdout, no network exposure) or `http`
(Streamable HTTP to a remote `url`, optional `headers`). When `type` is omitted, an entry with a `url` is `http` and
anything else is `stdio`. No other transport exists: an entry with `type: sse` passes `validate schema` and shows in
`describe config`, but every `atmos mcp` management command that parses the servers, `atmos mcp list` included, fails
with `invalid transport type`.

**Built-in presets of `atmos mcp add`.** There are exactly two:

| Preset | Entry written | Notes |
|---|---|---|
| `self` | `mcp.servers.atmos`: stdio, `command: atmos`, `args: [mcp, start]` | The default target: `atmos mcp add` with no argument means `add self` |
| `atmos-pro` | `mcp.servers.atmos-pro`: `http` with `url: https://atmos-pro.com/mcp` | A remote server |

`--name` overrides a preset's default key. AWS servers are added as stdio commands (for example `uvx ...`); there is no
`aws` preset.

**`self` and `mcp.enabled`.** Only `self` needs `mcp.enabled: true` (its entry runs `atmos mcp start`). When it is off,
`atmos mcp add self` prompts in an interactive terminal and writes `mcp.enabled: true` on confirm; without a TTY, in CI
or with `--yes`, it enables nothing and fails with a hint to run `atmos config set mcp.enabled true`. It checks before
writing. `atmos mcp add atmos-pro` does not need `mcp.enabled`.

**Adding other servers.** `atmos mcp add` takes at most **one** positional target: a preset name, an `http(s)://` URL
(written as an `http` entry with that `url`), or a stdio command given as **one quoted string**, which Atmos splits on
whitespace into `command` and `args`:

```shell
atmos mcp add "uvx awslabs.aws-pricing-mcp-server@latest" --description "AWS pricing"
atmos mcp add https://mcp.internal.example.com/mcp --name platform-tools -H "X-Team: platform"
```

Without `--name`, the server name is inferred from the URL or from the command's package argument. `--env KEY=VALUE`
(stdio) and `--header "Key: Value"` / `-H` (http) are repeatable; headers never go through `--env`. Other flags include
`--description`, `--identity`, `--force` and `--yes`.

**Which file `add` writes.** Without `--config`, `add` writes to the file whose value is in effect: an overwrite goes to
the highest-precedence file that already declares `mcp.servers.<name>`; a **new** server goes to the highest-precedence
file that already declares `mcp.servers` (typically an auto-discovered `.atmos.d/` or `atmos.d/` fragment); only when
nothing declares `mcp.servers` is the root `atmos.yaml` used. An active profile is searched ahead of the root, `add`
never creates new fragments, and `--config <file>` targets a file explicitly. `atmos mcp remove` uses the same
resolution.

**`add` and `remove` edit only Atmos configuration.** Neither touches an AI client's file. `add --install` additionally
pushes the new server into the AI clients detected in the project (`add` has no `--client` flag; with nothing detected
it only warns; to target one client use `atmos mcp install <name> --client ...`). After `remove`, run `atmos mcp
uninstall <name>` separately to take it out of clients.

**YAML functions in `env`.** Atmos YAML functions such as `!env` (with an optional default), `!exec`, `!repo-root` and
`!cwd` work in `mcp.servers.<name>.env` values. They are evaluated when `atmos.yaml` is loaded, so the server receives
the resolved string and `describe config` already shows it; `!env VAR default` with `VAR` unset uses the default.

**`optional`** (default `false`) changes one failure in Atmos AI commands: a server whose `identity` cannot be resolved
in the active auth context (no auth available, or the identity is not defined in the active profiles) is skipped with a
warning (`Skipping optional MCP server ...`) instead of being reported as a start error. Other start failures (a bad
command, a crashing subprocess) are handled the same with or without it, and it plays no part in which servers are
selected. It is meant for a shared `mcp.servers` config used by several repositories whose profiles do not all define
that identity.

**Atmos-only keys.** `description` (shown by `mcp list`/`status` and used by routing), `identity` and `optional` are
never copied into the client file that `atmos mcp export` writes; the exported entry has only `type`, `url`, `command`,
`args`, `env`, `headers` and `cwd`. For `auto_start`, `timeout`, and key-case handling in `env` and `headers`, check the
current docs.

See [MCP](/mcp), [Built-in presets](/mcp#built-in-presets), [MCP configuration](/cli/configuration/mcp), [YAML
functions in env values](/cli/configuration/mcp#yaml-functions-in-env-values), [atmos mcp add](/cli/commands/mcp/add)
and [atmos mcp remove](/cli/commands/mcp/remove).

### 5.2 Inspecting and managing external servers

**Client side and server side are independent.** Using external servers (`mcp.servers` with `atmos ai`, and `atmos mcp
list`, `status`, `test`, `tools`, `export`) does not require `mcp.enabled`, which only gates Atmos running **as** a
server (`atmos mcp start` and the `self` preset). Both sides can be on at once. Enabling `mcp.enabled` does not expose
external servers to AI clients; that takes `atmos mcp install` or `export`.

**What each command does:**

| Command | Starts servers? | Shows |
|---|---|---|
| `atmos mcp list` | No (reads configuration) | NAME, STATUS (always `stopped`), DESCRIPTION |
| `atmos mcp status` | Yes: every server, one after another, then stops them | NAME, STATUS, TOOLS (a count), DESCRIPTION |
| `atmos mcp test <name>` | Yes: one server | A check or cross per stage (start, handshake, tools, ping) and "N tools available" |
| `atmos mcp tools <name>` | Yes: one server, then shuts it down | One row per tool: TOOL and DESCRIPTION |
| `atmos mcp export` | No (writes a client config file) | - |

**Status values of `atmos mcp status`:** `running` (started, handshake done, ping succeeded), `degraded` (started but
the ping failed; the tool count is a separate column) and `error` (failed to start: bad credentials, command path or
network). `stopped` is what `mcp list` shows, not a status value. `status` checks all configured servers under one
120-second overall timeout; to check one server, use `atmos mcp test <name>` or `atmos mcp tools <name>`, which each
take exactly one name (the key under `mcp.servers`, as `mcp list` shows it; not a comma-separated list).

**Tool names.** To see the **names** of the tools a server offers (for example before listing them for a client or a
subagent), use `atmos mcp tools <name>`; `status` shows only a count and `test` only "N tools available".

**A server that cannot start** still gets a `status` row: STATUS `error`, TOOLS `0`, and the start error appended to its
DESCRIPTION in parentheses, cut short (for example `AWS Security (credentials not configured)`). For the full message
and the stage that failed, run `atmos mcp test <name>`, which prints `Error: <message>` after the stages.

**Atmos Pro reminder.** When `settings.pro.workspace_id` is set but no `mcp.servers` entry has the URL
`https://atmos-pro.com/mcp`, `atmos mcp list` and `status` print a reminder to run `atmos mcp add atmos-pro`. The check
matches the URL, not the key: an entry keyed `atmos-pro` with another URL still gets the reminder, and the Atmos Pro URL
under another name does not. Atmos never adds the server by itself.

**Malformed entries break the mcp commands only.** A stdio entry with no `command`, a `timeout` that is not a duration,
or a `url` that is not http(s) is not caught by `atmos validate schema`, `describe config` or unrelated commands such as
`atmos list stacks` (all exit 0). It makes `atmos mcp list` fail (exit 1, for example `MCP server command must not be
empty`), even though `list` starts nothing, because every mcp management command parses all entries first; the broken
entry is not skipped.

For the flags of `list` and `tools`, the exit code of `test` when a stage fails, `restart`, and passing a name to
`status`, check the current docs.

See [atmos mcp list](/cli/commands/mcp/list), [atmos mcp status](/cli/commands/mcp/status), [atmos mcp
test](/cli/commands/mcp/test), [atmos mcp tools](/cli/commands/mcp/tools) and [Managing servers](/mcp#managing-servers).

### 5.3 Atmos Auth, the toolchain, routing and export

**Credentials through `identity`.** When a server sets `identity`, Atmos authenticates through that Atmos Auth identity
chain, writes isolated credential files under `~/.aws/atmos/<realm>/`, and injects `AWS_SHARED_CREDENTIALS_FILE`,
`AWS_CONFIG_FILE`, `AWS_PROFILE` (and `AWS_REGION`) into the server subprocess environment, so the server's AWS SDK
finds credentials with no keys in `atmos.yaml`. `identity` names an identity from the Atmos `auth` section, not an AWS
CLI profile. Servers without `identity` get no injected credentials.

```yaml
mcp:
  servers:
    aws-cost:
      command: uvx
      args: ["awslabs.cost-explorer-mcp-server@latest"]
      description: "AWS cost and usage"
      identity: billing-readonly
```

**Management commands use the same start path.** `atmos mcp test`, `tools`, `status` and `restart` start servers like
Atmos AI does: the command is resolved through the toolchain and `identity` servers get credentials injected. To test an
identity-backed server locally, log in first (for example `atmos auth login billing-readonly`) and then run `atmos mcp
test aws-cost`; no `atmos auth exec` wrapper is needed.

**Toolchain.** Atmos resolves a server's `command` (for example `uvx` or `npx`) through the project's Atmos toolchain
(tools pinned in `.tool-versions`, such as `uv` aliased to `astral-sh/uv` and installed with `atmos toolchain install`)
and prepends the toolchain bin directory to the server's `PATH`, so the server starts even when `uvx` is not on the
system `PATH`. With no toolchain configured, the system `PATH` is used. Atmos resolves the `uv` binary; the server
package itself is still fetched by `uvx`. There is no per-server `toolchain:` key.

**Smart routing (API providers).** `mcp.routing.enabled` (default `true`) applies when more than one server is
configured and the question is known: before starting any server, Atmos sends the question plus each server's NAME and
DESCRIPTION to the provider and model of `ai.default_provider` (only `max_tokens` is lowered for this call), and starts
only the servers it returns. Good `description` values therefore drive routing. There is no separate routing model
setting, and routing never looks at tool lists (servers are not started yet).

**When every server starts** (API provider, several servers): `mcp.routing.enabled: false`; `atmos ai chat` without
`--mcp` (the question is not known when servers start); and a routing call that fails or returns no valid names (Atmos
warns and falls back to all servers). `--mcp aws-docs` starts only `aws-docs`, and `--no-tools` or
`ai.tools.enabled: false` start no MCP server at all.

**`--mcp`** on `atmos ai ask`, `chat` and `exec` (comma-separated or repeated, env `ATMOS_AI_MCP`) names the servers to
start and skips routing (it replaces the routed selection). A name that is not under `mcp.servers` only produces a
warning listing the available names; the valid names still start.

**CLI providers: pass-through.** With `claude-code`, `codex-cli`, `copilot-cli`, `opencode` or `gemini-cli`, Atmos does
not start or bridge the servers itself: it passes the configured servers to the CLI tool (for example Claude Code gets
a per-run `--mcp-config` temporary file, deleted after the run; Gemini CLI gets `.gemini/settings.json` in the current
directory, backed up and restored). Routing is skipped, and identity-backed servers run through an `atmos auth exec`
wrapper in the CLI's own process tree, so when a profile defines the identities, `ATMOS_PROFILE` must be exported in the
shell (passing `--profile` to `atmos ai ask` is not enough).

**`atmos mcp export`** writes a client config from `mcp.servers` for IDEs and other harnesses:

- Every stdio server with `identity` becomes `command: atmos` with `args: [auth, exec, -i, <identity>, --, <original
  command>, <original args>...]`, so credentials are resolved when the IDE launches it (no keys are written).
- Servers without `identity` keep their command; `http` servers are written with `type: http` and their `url`.
- The default output is `.mcp.json` in the current directory; `--output`/`-o` picks another path. A path ending in
  `.toml` produces Codex TOML (an `mcp_servers` table); any other extension produces JSON with an `mcpServers` object.
  There is no `--format` flag and no stdout mode. Missing parent directories are created, and the file is written with
  owner-only permissions (`0600`).

```shell
atmos mcp export                          # .mcp.json
atmos mcp export -o tools/codex.toml      # Codex TOML
```

See [Auth integration](/cli/configuration/mcp#auth-integration), [Toolchain
integration](/cli/configuration/mcp#toolchain-integration), [Smart routing](/cli/configuration/mcp#smart-routing), [CLI
provider MCP pass-through](/cli/configuration/mcp#cli-provider-mcp-pass-through) and [atmos mcp
export](/cli/commands/mcp/export).

## 6. Agent skills and the language server (10%)

### 6.1 Agent skills

Agent skills are knowledge packages (Atmos conventions and patterns) for AI assistants, following the Agent Skills open
standard. In Atmos AI they become the system prompt of `atmos ai chat` (2.2) and of `--ai --skill` (2.4).

**Skills and MCP are two layers.** MCP (the Atmos MCP server from `atmos mcp start`, plus external servers in
`mcp.servers`) gives an assistant **tools**: live data and execution. Skills give **knowledge**: conventions and
patterns. One prompt can pull live data through MCP and apply skill patterns. A skill alone cannot query stacks, and MCP
alone does not teach conventions. Installing skills installs only skills: no hooks, agents, MCP configuration or plugin
dependencies from a marketplace source, and it does not register the Atmos MCP server in a client.

**Installing.** The official Atmos skills are embedded in the atmos binary:

```shell
atmos ai skill install atmos-terraform       # one bundled skill, offline
atmos ai skill install                       # every bundled skill, offline
atmos ai skill install cloudposse/atmos      # from the GitHub repository instead of the embedded catalog
```

A bare bundled name installs with no network or Git clone (and does not use a marketplace); install with no argument
is not an error.

**Updating.** Installing copies a skill's content at that moment. Upgrading the atmos binary does not refresh
previously installed content: run `atmos ai skill update` (one name, or no name for every installed bundled skill with
a newer catalog version). `atmos ai skill sync --frozen` and `atmos version track update` do something else. For how
`update` treats skills installed from GitHub, check the current docs.

**Distribution to AI clients.** `install` distributes to three clients only:

| `--client` | Project scope | `--scope user` (or `--global`) |
|---|---|---|
| `claude-code` | `.claude/skills/` | `~/.claude/skills/` |
| `vscode` (VS Code and GitHub Copilot) | `.github/skills/` | `~/.copilot/skills/` |
| `gemini` | `.gemini/skills/` | `~/.gemini/skills/` |

Codex and Cursor are not targets of `--client`. Without `--client` or `--all-clients`, detected clients are used. In CI
or without a TTY, install and uninstall use project scope.

**`--path <dir>`** adds a manual install directory alongside the canonical Atmos copy and skips distribution to AI
clients: `--scope`, `--global`, `--client` and `--all-clients` are then ignored (with a warning) and not saved for later
updates. A relative `--path` resolves against the current working directory. For the canonical install location, check
the current docs.

**Skipping confirmation in scripts.**

| Command | Skip the prompt | `--force` |
|---|---|---|
| `install`, `update` | `-y, --yes` | Replaces modified owned copies; does **not** skip confirmation |
| `uninstall` | `-f, --force` (there is no `--yes`) | Also allows deleting modified owned copies; never deletes unowned directories or symlinks |

**Listing.** `atmos ai skill list` shows the whole bundled catalog plus installed skills, offline (the catalog is
embedded): a filled dot marks an installed skill, a hollow dot one available to install. `--installed` shows only
installed skills; `--format json|yaml|csv|tsv` drops the prose header and ignores `--detailed`. It needs no `ai` section
and no `ai.enabled`. For the number of bundled skills, check the current docs.

**`ai.skills` entries.** An entry is either a declarative **source** (`source`, `ref`, `kind`, `subpath`, `plugins`,
`include`, `exclude`, `clients`, `scope`) or an **inline** skill (`display_name`, `description`, `system_prompt`, ...),
never both. A bad entry fails config loading for every Atmos command, `describe config` and `validate stacks` included,
with `invalid skill source`:

```yaml
ai:
  skills:
    team:
      source: ./team-skills
      clients: [claude-code]
      system_prompt: "Review stacks."     # error: team mixes source and inline fields
    reviewer:
      display_name: Reviewer
      system_prompt: "Review stacks."
      clients: [claude-code]               # error: reviewer requires source (clients is a source field)
```

A source entry with `source`, `kind: marketplace`, `plugins`, `ref` and `scope`, a plain inline skill, and a source with
`clients` all load fine. For which inline fields are required, check the current docs.

**Declarative sources.**

- `atmos ai skill add <source> --name <label>`, `set` and `remove` only edit the configuration; nothing is installed or
  removed until `atmos ai skill sync`.
- `sync --check` checks offline without writing and exits nonzero for missing, stale, modified or obsolete copies; it
  cannot be combined with `--dry-run` (which previews reconciliation).
- A plain `sync` keeps obsolete owned copies and reports them; `sync --prune` removes unchanged obsolete owned copies.
- `sync --frozen` requires matching locks and may install missing copies.
- Commit `skills.lock.yaml` (and the version lock); ignore `.atmos/skills/` in Git.

See [atmos ai skill](/cli/commands/ai/skill), [Skills configuration](/cli/configuration/ai/skills), [Declarative
sources](/cli/configuration/ai/skills#declarative-sources), [Agent skills directory](/ai/skills) and [Agent
skills](/ai#agent-skills).

### 6.2 The Atmos language server

`atmos lsp start` runs the Atmos Language Server for editors.

| Flag | Default | Notes |
|---|---|---|
| `--transport` | `stdio` | `stdio`, `tcp` or `websocket` |
| `--address` | `localhost:7777` | Used by `tcp` and `websocket` (one default for both) |

There is no `--stdio` flag: editors pass `--transport stdio` or nothing.

**Choosing a transport:**

| Transport | Use case |
|---|---|
| `stdio` (default) | A local editor that launches `atmos lsp start` itself (VS Code, Neovim, Helix, Zed, ...); each editor runs its own process |
| `tcp` | Remote development, or an editor that cannot spawn a stdio process; start the server separately and connect to `host:port` |
| `websocket` | Web-based editors |

**Security.** `stdio` has no network exposure. `tcp` and `websocket` should bind to `localhost` only, remote access
should go through SSH tunneling, and the server must never be exposed directly to the internet: it has no
authentication and no TLS flags.

**Logs.** In stdio mode stdout is the LSP protocol channel, so the startup banner ("Starting Atmos LSP server...") and
logs go to stderr. To debug, raise the log level and capture stderr, for example `ATMOS_LOGS_LEVEL=Debug atmos lsp
start --transport stdio 2>atmos-lsp.log`, and read the editor's own LSP log (VS Code Output panel, Neovim `:LspLog`).
Redirecting stdout breaks the editor connection, and no log file is written unless you redirect stderr.

**What gets validated.** The server validates only documents the editor has **open**: it re-validates the whole unsaved
buffer on open, on every change (full-document sync) and on save, and when a document is closed it publishes an empty
diagnostics list, clearing its problems. It does not scan the repository. It treats two kinds of documents differently:

| Document | Checks |
|---|---|
| Atmos CLI configuration: `atmos.yaml`/`atmos.yml`, hidden `.atmos.yaml`, files under `atmos.d/` or `.atmos.d/`, project profile fragments under `.atmos/profiles/` | The same generated JSON Schema as `atmos validate schema` |
| Other YAML (stack manifests) | YAML syntax plus Atmos structure checks: `import` must be a list; `components`, `components.terraform` and `vars` must be maps |

Fields the schema marks `deprecated: true` are reported as **warnings**, never errors, with migration guidance when the
schema has an `x-atmos-replacement` hint; schema violations remain errors. The server never blocks a save.

**Capabilities today:** hover documentation for Atmos keywords (`import`, `components`, `vars`, `settings`,
`metadata`, ...) and diagnostics for YAML syntax errors in open `.yaml`/`.yml` files. Code actions (quick fixes), Rename
Symbol and Find References are not implemented. For completion, go to definition and diagnostic positions, check the
current docs.

**The `lsp` section of `atmos.yaml`.** `lsp.enabled` defaults to `false`. Each `lsp.servers.<name>` entry recognizes
`command`, `args`, `filetypes` (file extensions such as `yaml`, `yml`, not globs), `root_patterns` and
`initialization_options` (a nested YAML map). For what these settings do at run time, check the current docs.

```yaml
lsp:
  enabled: true
  servers:
    yaml-ls:
      command: yaml-language-server
      args: ["--stdio"]
      filetypes: [yaml, yml]
      root_patterns: [atmos.yaml]
      initialization_options:
        yaml: {validate: true}
```

See [Atmos LSP](/lsp), [LSP server](/lsp/lsp-server), [LSP client](/lsp/lsp-client), [atmos lsp
start](/cli/commands/lsp/start) and [LSP configuration](/cli/configuration/lsp).

## Key Concepts Cheat Sheet

### Configuration

| Concept | Remember |
|---|---|
| AI gate | `ai.enabled: true` only; other keys and `ATMOS_AI_ENABLED` do not enable |
| Where `ai` is read | `atmos.yaml`, fragments, profiles; a stack `ai:` block is ignored |
| Profiles | Deep-merge into `ai`; `--profile=<name>` after the command word |
| `model` | Per provider; top-level `ai.model` silently dropped |
| `timeout_seconds` | Default 60; claude-code approval wait not counted; no `--timeout` on ask |
| `max_tool_iterations` | Default 25; tool rounds, not tokens or turns |
| History limits | Default 0 = unlimited; stricter wins; trims what is sent only |
| `max_tokens` | Per response; sent as `max_completion_tokens` for o-series |
| Context | Discovery (`context.*`) or stack-file fallback (`max_context_files` 10, `max_context_lines` 500), never both |

### Providers

| Concept | Remember |
|---|---|
| Auto-detect order | `claude-code`, `codex-cli`, `copilot-cli`, `opencode`, `gemini-cli`, then `anthropic` |
| `binary` | Runs the CLI; never used for detection |
| Missing CLI binary | Explicit provider fails `CLI provider binary not found`; no fallback |
| No key needed | `ollama`, `bedrock`, CLI providers |
| Bedrock | `base_url` = region (default `us-east-1`); default model `global.` profile; IAM on three resources |
| Azure | `azureopenai`; `model` = deployment name; `base_url` mandatory |
| GitHub Models | `permissions: models: read` + built-in token |
| claude-code settings | `max_turns` (5), `max_budget_usd`, `allowed_tools`; not `full_auto` |
| Gemini CLI | MCP blocked for personal Google accounts |

### Instructions and sessions

| Concept | Remember |
|---|---|
| ATMOS.md | Opt-in; set `file`; never created by Atmos; sent as-is; missing file skipped |
| In chat | Read once at start; added after the history window |
| Caching | anthropic and bedrock; prefix caching; others ignore the `cache` block |
| Sessions | Opt-in; `sessions.db` in `.atmos/sessions`; no keys stored |
| `--session` | Resume or create; shared by chat, ask, exec; ignored with a warning when sessions are off |
| Chat without `--session` | New `session-YYYYMMDD-HHMMSS` |
| `clean` | Default 30d; `m` = months; `0d` = all; age from last update |
| Export | `--output` required; `--format` > extension > JSON; Markdown not importable |
| Import | Name clash fails unless `--overwrite` or `--name`; `message_count` validated |
| Auto-compact | Needs `max_history_messages`; `0.75`, `0.4`, `preserve_recent` 10 |

### Commands

| Concept | Remember |
|---|---|
| `ai ask` | Positional args only, no stdin, no `--provider`; answer on stdout |
| Follow-up | stdin and stdout are TTYs and not CI |
| `ai chat` | No args; only `--session` and `--mcp` |
| Chat keys | Ctrl+A skills, Ctrl+P provider, Ctrl+L sessions, Ctrl+N new |
| `ai exec` | One arg or stdin; `--format` text, json or markdown; `-p/--provider` |
| exec JSON | Always `success`, `response`, `tokens`, `metadata`; pre-execution failures print no JSON |
| exec `--context` | Only way exec adds stack context; `send_context` is ask-only |
| `--ai` | Needs `ai.enabled`; same exit code; analysis on stderr; empty success skipped |
| `--skill` | Needs `--ai`; unknown name fails; prompts prepended in order |
| `atmos.ai` / `atmos.mcp` | Stream by default; `check = True`; lists repeat flags; `start` blocks |

### Tools and permissions

| Concept | Remember |
|---|---|
| Tools default | `ai.tools.enabled: false` |
| Modes | `require_confirmation` (default), `allow`, `yolo`; `prompt` is invalid |
| `allowed` | Registration filter and auto-approve; trailing `*` prefix match |
| `allowed` + `restricted` | Auto-approved |
| Old list names | `allowed_tools` / `blocked_tools` / `restricted_tools` dropped silently |
| Prompt choices | Allow once (default), Always allow, Deny once, Always deny |
| Saved decisions | `.atmos/ai.settings.local.json` |
| Bash approvals | Exact command for claude-code |
| No TTY (claude-code) | ask fails with hints |
| Tool timeout | Fixed 30 seconds |
| Path protection | Inside each file tool; every mode |
| `execute_atmos_command` | No `atmos` prefix; same binary; base path; no shell |
| Data sent | Metadata first; tool output only after a call; `send_context` default false |
| Masking | `ANTHROPIC_API_KEY` value masked automatically |

### MCP server

| Concept | Remember |
|---|---|
| Opt-in | `mcp.enabled: true`; `ai.enabled` alone is not enough |
| Transport | Flags only; `stdio` default; http on `localhost:8080`, endpoint `/`, `/health` |
| Container | `--host 0.0.0.0` |
| Securing http | Reverse proxy with TLS and auth, or SSH tunnel |
| Startup | Base config only; stacks lazy |
| Tool set | Full AI tool set; narrowed by `ai.tools.allowed`; no `mcp.tools` |
| Not exposed | External servers, skills, resources, prompts |
| Tool errors | `isError: true` result; connection kept |
| Config discovery | Working directory: set `cwd`, `--chdir`, `ATMOS_CLI_CONFIG_PATH` |
| Debug | `ATMOS_LOGS_LEVEL=Debug`; stderr; restart after config changes |
| Subagent names | `mcp__<server-key>__<tool>` |

### Clients and install

| Concept | Remember |
|---|---|
| Claude Code | `.mcp.json` (project), `~/.claude.json` (user) |
| VS Code | `.vscode/mcp.json`, key `servers` |
| `mcp install` | Only `mcp.servers` entries; default project scope; `-g` = user |
| User-scope-only clients | Claude Desktop, Windsurf, Cline, Cline CLI, Antigravity, Copilot CLI |
| User scope | Adds `cwd` to stdio entries without one |
| Detection | Files and folders; nothing detected = nothing written |
| Conflicts | `--force` overwrites; `--yes` skips; identical = "Already configured" |
| `mcp uninstall` | Client files only; names default to current `mcp.servers` |

### External servers

| Concept | Remember |
|---|---|
| Presets | `self` (`mcp.servers.atmos`, default target) and `atmos-pro` (http) |
| Transports | `stdio`, `http`; `url` implies http; `sse` fails mcp commands |
| `add` target | One positional; quote a command; name inferred |
| `add` file | File already declaring the key, else root `atmos.yaml` |
| `add`/`remove` | Atmos config only; `--install` pushes to detected clients |
| Client side | Needs no `mcp.enabled` |
| `list` / `export` | Start nothing |
| `status` | running, degraded (ping failed), error |
| Names of tools | `atmos mcp tools <name>` |
| Malformed entry | `mcp list` fails; `validate schema` passes |
| `identity` | Credential files + `AWS_*` profile env in the subprocess |
| Routing | Name and description to `ai.default_provider`; default on |
| `--mcp` | Replaces routing; unknown name warns |
| CLI providers | Pass-through; no routing; export `ATMOS_PROFILE` |
| `export` | `.mcp.json` default; `.toml` = Codex; `0600`; identity -> `atmos auth exec` wrapper |

### Skills and LSP

| Concept | Remember |
|---|---|
| Bundled skills | Embedded; offline install; no argument = all |
| After upgrade | `atmos ai skill update` |
| Skill clients | `claude-code`, `vscode`, `gemini` only |
| `--path` | Extra directory; no client distribution |
| Confirmation | `install`/`update` `--yes`; `uninstall` `--force` |
| `skill list` | Offline catalog; no `ai.enabled` needed |
| `ai.skills` | Source or inline, never both; bad entry fails every command |
| Declarative | `add`/`set`/`remove` config only; `sync` installs; `--check` offline |
| `lsp start` | `stdio` default; `--address localhost:7777`; no `--stdio` |
| LSP validation | Open documents; config files vs schema, stacks structural; deprecated = warning |
| LSP capabilities | Hover, YAML syntax diagnostics; no code actions, rename, references |
| `lsp` section | `enabled` default false; `filetypes` are extensions; server keys `command`, `args`, `filetypes`, `root_patterns`, `initialization_options` |

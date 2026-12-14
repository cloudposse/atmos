# Atmos Certified Specialist - AI & MCP (ACS-AI-001) - Practice Exam 1 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require two or three answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 3.1 -->

During `atmos ai chat`, a developer asks the AI to change `instance_type` for the `eks` component in the
`prod-use2` stack. The edit must land in whichever manifest defines that value today, even when the value comes
from a catalog import. Which Atmos AI tool fits this request?

- a) `atmos_config_set`, which edits a dot-notation path in the active `atmos.yaml`
- **b) `atmos_stack_config_set`, which finds the defining manifest by provenance** <-
- c) `write_stack_file`, which writes or rewrites a stack file at a path the AI chooses
- d) `atmos_vendor_config_set`, which edits a dot-notation path in `vendor.yaml`

> **Explanation:** `atmos_stack_config_set` takes a component-relative path such as `vars.instance_type` for a
> component in a stack and uses provenance to edit the manifest that defines the effective value; it requires
> confirmation by default. `atmos_config_set` edits the Atmos CLI configuration, not stack manifests.
> `write_stack_file` writes a whole file at a path the model picks, with no provenance lookup, and
> `atmos_vendor_config_set` edits vendor manifests.

---

### Question 2
<!-- objective: 3.1 -->

During `atmos ai chat` with tools enabled, a developer asks: "Show the `instance_type` of the `eks` component in
every stack that uses it, side by side." Which Atmos AI tool answers this in a single call?

- **a) `atmos_list_values` with `component: eks` and the query `.vars.instance_type`** <-
- b) `atmos_describe_component` with only `component: eks`, which covers every stack
- c) `atmos_stack_config_get` with `component: eks` and `path: vars.instance_type`
- d) `atmos_list_components` with `type: terraform`, which shows each component's vars

> **Explanation:** `atmos_list_values` lists a component's values, or a subset selected by a YQ query such as
> `.vars`, across every stack where the component is used, which is the cross-stack comparison asked for.
> `atmos_describe_component` and `atmos_stack_config_get` both require a stack and answer for one stack per call, and
> `atmos_list_components` returns unique component names without their values.

---

### Question 3
<!-- objective: 1.1 -->

A platform team adds this `ai` section to `atmos.yaml`:

```yaml
ai:
  default_provider: anthropic
  sessions:
    enabled: true
  providers:
    anthropic:
      model: claude-sonnet-4-6
```

What happens when a developer runs `atmos ai sessions list`?

- a) It lists the sessions, because enabling sessions turns on the AI features they need
- b) It lists the sessions, because a default provider with a provider entry enables AI
- c) It fails only when the `anthropic` entry has no API key configured for it
- **d) It fails with "AI features are not enabled", because `ai.enabled` is not `true`** <-

> **Explanation:** Every AI command, including `atmos ai sessions`, checks `ai.enabled` first, and it defaults to
> `false`; the error hint suggests `atmos config set ai.enabled true`. Enabling a sub-feature such as sessions or
> configuring a provider does not enable AI, and the check runs before any provider client is built, so the
> provider credentials never come into play.

---

### Question 4
<!-- objective: 1.2 -->

Which TWO settings under `ai.providers.claude-code` change how Atmos invokes the Claude Code CLI? (Select TWO)

- a) `full_auto: true`, to let Claude Code run its tools without asking
- **b) `max_turns: 12`, to raise the limit on agentic turns per run** <-
- c) `max_tokens: 16000`, to allow longer answers from Claude
- **d) `max_budget_usd: 2.5`, to cap the cost of a single run** <-
- e) `base_url: https://claude-gateway.example.com`, to route requests through a gateway

> **Explanation:** Atmos passes `max_turns` to Claude Code as `--max-turns` (5 when unset) and `max_budget_usd` as
> `--max-budget-usd`. `full_auto` applies only to the Codex CLI, Copilot CLI and opencode providers. `max_tokens`
> and `base_url` are settings of API providers; Claude Code manages tokens and its endpoint itself, and the
> claude-code client never reads them.

---

### Question 5
<!-- objective: 5.1 fixture: q0005 -->

In a project with `mcp.enabled: true`, a developer runs `atmos mcp add` with no argument and then
`atmos mcp add atmos-pro`. Which entries does `mcp.servers` hold afterwards?

- a) `self` running `atmos mcp start`, and `atmos-pro` as a stdio server run by `npx`
- b) Only `atmos-pro`, because `atmos mcp add` with no argument stops and asks for a target
- **c) `atmos` with `command: atmos` and `args: [mcp, start]`, and `atmos-pro` as an `http` entry with a URL** <-
- d) `atmos` as an `http` entry for `localhost:8080`, and `atmos-pro` as an `http` entry with a URL

> **Explanation:** `atmos mcp add` with no target means `atmos mcp add self`, and the `self` preset writes a stdio
> entry under the key `atmos` that runs `atmos mcp start`. The `atmos-pro` preset writes a remote `http` entry that
> points at the Atmos Pro MCP endpoint. The `self` preset is not stored under the key `self`, it is not an HTTP
> endpoint, and the Atmos Pro preset is not an `npx` command.

---

### Question 6
<!-- objective: 2.2 fixture: q0006 -->

Which TWO flags does `atmos ai chat` accept? (Select TWO)

- **a) `--session review`** <-
- b) `--no-tools`
- c) `--provider azureopenai`
- **d) `--mcp aws-docs`** <-
- e) `--format markdown`

> **Explanation:** `atmos ai chat` has two command flags: `--session` to resume or create a named session and
> `--mcp` to choose external MCP servers. `--no-tools` belongs to `ask` and `exec`, a per-run `--provider` exists
> only on `exec` (in chat, switch providers with Ctrl+P or set `ai.default_provider`), and `--format` is an `exec`
> output option. Each of those fails in chat with an "unknown flag" error.

---

### Question 7
<!-- objective: 6.1 fixture: q0007 -->

A developer works on a workstation with no internet access and wants the `atmos-terraform` agent skill. Which
statement about `atmos ai skill install` is true?

- **a) `atmos ai skill install atmos-terraform` installs it from the catalog embedded in the binary** <-
- b) `atmos ai skill install atmos-terraform` clones `cloudposse/atmos`, so it needs Git access
- c) `atmos ai skill install atmos-terraform` downloads the skill from the agentskills.io marketplace
- d) `atmos ai skill install` with no source fails, so each bundled skill must be named in turn

> **Explanation:** The official Atmos skills are embedded in the `atmos` binary, so installing one by its bare name
> works fully offline, with no network or Git clone. A bare name is not looked up in a marketplace, and running the
> command with no source installs every bundled skill at once. Only a repository source such as
> `cloudposse/atmos` installs from GitHub instead of the embedded catalog.

---

### Question 8
<!-- objective: 5.1 fixture: q0008 -->

A developer reads that `atmos mcp add` has built-in presets and runs `atmos mcp add aws-docs`, hoping to get the AWS
documentation server. What does the command write to `mcp.servers`?

- a) An entry `aws-docs` that runs the AWS documentation server through `uvx`
- b) Nothing: it fails with an unknown-preset error that lists `self` and `atmos-pro`
- c) An `http` entry `aws-docs` that points at an AWS-hosted documentation endpoint
- **d) An entry `aws-docs` with `command: aws-docs`, since only `self` and `atmos-pro` are presets** <-

> **Explanation:** The only built-in presets are `self` and `atmos-pro`. Any other target that is not an
> `http(s)://` URL is taken as a stdio command, and the server name is inferred from it, so the entry runs a program
> called `aws-docs`. Atmos has no catalog of third-party servers, so it neither fills in a `uvx` package nor an
> endpoint URL, and an unknown name is not rejected as a preset.

---

### Question 9
<!-- objective: 5.2 fixture: q0009 -->

`atmos mcp status` prints one external server with STATUS `degraded`. What does that status mean?

- a) The server started but exposes no tools, so its TOOLS column shows 0
- **b) The server started, but the ping check against it failed** <-
- c) The server is configured but stopped, the same state `atmos mcp list` reports
- d) The server could not start, for example because of a bad command or credentials

> **Explanation:** `atmos mcp status` starts every configured server, runs the handshake, counts its tools, pings it
> and stops it again. `running` means the ping succeeded, `degraded` means the server started but the ping failed,
> and `error` means it failed to start. The tool count is a separate column, and `stopped` is what `atmos mcp list`
> shows, because `list` starts nothing.

---

### Question 10
<!-- objective: 6.1 -->

A team installed the Atmos agent skills into Claude Code with `atmos ai skill install`. A developer now wants
Claude to answer "which stacks use the `rds` component today?" from live data, following Atmos conventions. What is
still missing?

- **a) The Atmos MCP server: skills give Claude knowledge, and MCP tools give it live data** <-
- b) Nothing, because installing the skills also registered the Atmos MCP server in Claude Code
- c) Nothing, because the `atmos-stacks` skill queries the stack manifests when it is loaded
- d) Removing the skills, because MCP tools already carry the Atmos conventions on their own

> **Explanation:** Skills and MCP are two layers: skills carry Atmos patterns and conventions, while the Atmos MCP
> server (and any external servers) provide tools for live data and execution. Skill installation installs only
> skills, not MCP configuration, so the server must be connected separately. A skill cannot query stacks on its own,
> and MCP alone does not teach conventions.

---

### Question 11
<!-- objective: 4.1 fixture: q0011 -->

A developer starts the Atmos MCP server with `atmos mcp start --transport http` and no other flags. Where does the
server listen?

- a) Nowhere, because `--host` and `--port` are required with the `http` transport
- b) On `0.0.0.0:8080`, so other machines on the network can reach it
- c) On `localhost:3000`, the default port of the `http` transport
- **d) On `localhost:8080`** <-

> **Explanation:** `--host` defaults to `localhost` and `--port` to `8080`, and both apply only to the `http`
> transport; without `--transport` the server uses stdio. Neither flag is required. Binding to `0.0.0.0` must be
> asked for explicitly, and `3000` appears only as an example value, not as the default.

---

### Question 12
<!-- objective: 5.2 fixture: q0012 -->

A project has this `mcp` section, and `atmos validate schema` and `atmos list stacks` both succeed:

```yaml
mcp:
  servers:
    aws-docs:
      command: uvx
      args: ["awslabs.aws-documentation-mcp-server@latest"]
    aws-pricing:
      args: ["awslabs.aws-pricing-mcp-server@latest"]
      description: "AWS pricing lookups"
```

What does `atmos mcp list` do?

- a) It lists both servers with STATUS `stopped`, because `list` never starts a server
- b) It lists only `aws-docs` and prints a warning that `aws-pricing` was skipped
- c) It lists both servers and shows `aws-pricing` with the STATUS `error`
- **d) It fails with "MCP server command must not be empty" and lists no server** <-

> **Explanation:** Every `atmos mcp` management command parses all server entries first, and a stdio entry without
> a `command` stops that parse with an error, even though `list` starts nothing. The broken entry is not skipped or
> marked, so neither server is listed. Schema validation and unrelated commands do not check MCP server entries,
> which is why they still pass.

---

### Question 13
<!-- objective: 3.2 -->

A nightly CI job runs `atmos ai ask` with `default_provider: claude-code` and no `ai.tools.mode` setting. Claude
requests a tool that needs approval, and the job has no terminal. What happens?

- **a) The command fails with an error that suggests `mode: allow` or `allowed_tools`** <-
- b) It waits for an answer until `ai.timeout_seconds` runs out, then fails
- c) The request is denied silently, and Claude finishes the run without the tool
- d) The request is approved, because Atmos treats a missing terminal like `--yes`

> **Explanation:** With the `claude-code` provider, an approval that needs a terminal when none is available stops
> the run with an error. The error suggests running in a terminal, setting `ai.tools.mode: allow` (or `yolo` in an
> isolated runner), or listing the tool in `ai.providers.claude-code.allowed_tools`. Atmos does not wait for input,
> does not deny silently and continue, and does not approve on its own.

---

### Question 14
<!-- objective: 5.3 -->

`atmos.yaml` sets `ai.default_provider: anthropic` and `ai.tools.enabled: true`, defines four servers in
`mcp.servers` and leaves `mcp.routing` at its default. A developer runs `atmos ai ask "What did EC2 cost last month?"` without `--mcp`. How does Atmos
decide which servers to start?

- **a) It sends the question and each server's name and description to the default provider** <-
- b) It asks a smaller model set under `mcp.routing.model` to choose from the tool lists
- c) It starts all four servers and keeps those whose tool names match words in the question
- d) It matches keywords of the question against the server names locally, without a provider call

> **Explanation:** Smart routing is on by default and, with more than one server and a question, sends the question
> plus each server's name and description to the `ai.default_provider` provider and model, then starts only the
> servers it returns. Routing has only an `enabled` setting, so there is no separate routing model, and servers are
> not started before the choice, so their tool lists are not used. Good `description` values matter for this step.

---

### Question 15
<!-- objective: 2.1 -->

A script runs `echo "Which stacks use the vpc component?" | atmos ai ask`. What happens?

- a) The question is read from standard input, the same way `atmos ai exec` reads it
- b) Atmos opens an input prompt and waits for the question to be typed
- **c) It fails with a usage error, because `ask` takes the question only as arguments** <-
- d) The question is read from standard input once `ai.send_context` is enabled

> **Explanation:** `atmos ai ask` needs at least one positional argument and joins several words into one question;
> it never reads standard input, so the piped call fails with a usage error before any provider call. Reading the
> prompt from standard input is a feature of `atmos ai exec`. No setting such as `send_context` changes how `ask`
> receives its question.

---

### Question 16
<!-- objective: 1.1 fixture: q0016 -->

A developer wants one model for all providers and writes:

```yaml
ai:
  enabled: true
  default_provider: openai
  model: gpt-4.1
  providers:
    openai:
      max_tokens: 8192
```

What is the result?

- a) `atmos validate schema` rejects `model` as an unknown key in the `ai` section
- b) The `openai` provider uses `gpt-4.1`, because a top-level `model` fills in for providers
- **c) The top-level `model` is dropped at load, so `openai` uses its built-in default model** <-
- d) `atmos describe config` shows `ai.model: gpt-4.1`, but no provider ever reads it

> **Explanation:** `model` is a per-provider setting under `ai.providers.<name>.model`; the `ai` section has no
> top-level `model` key, so the value is silently dropped when the configuration loads and the provider keeps its
> built-in default. `atmos validate schema` still passes, and `atmos describe config` does not show the dropped key
> at all.

---

### Question 17
<!-- objective: 3.2 fixture: q0017 -->

A team wants the AI to ask before each tool that needs approval and writes:

```yaml
ai:
  enabled: true
  tools:
    enabled: true
    mode: prompt
```

What do `atmos validate schema` and `atmos validate stacks` report?

- a) Both pass, because `prompt` is an accepted alias of `require_confirmation`
- **b) `validate schema` fails and lists the valid values, while `validate stacks` passes** <-
- c) Both pass, and AI commands quietly fall back to `require_confirmation` at run time
- d) `validate stacks` fails, because the `ai` section is validated with the stack manifests

> **Explanation:** `ai.tools.mode` accepts only `require_confirmation` (the default, which prompts), `allow` and
> `yolo`. `atmos validate schema` rejects `prompt` and lists the valid values, while stack validation does not check
> the `ai` section. There is no `prompt` alias, and the AI commands stop with an invalid-mode error instead of
> falling back to a default.

---

### Question 18
<!-- objective: 2.1 -->

With `default_provider: claude-code`, a developer asks a long multi-step question. Claude reaches its turn limit
before it writes any answer text. What does `atmos ai ask` do?

- **a) It exits with an error whose hint says to raise `ai.providers.claude-code.max_turns`** <-
- b) It prints an empty answer and exits 0, because the run itself did not fail
- c) It retries the question once with twice the turn limit, then prints the answer
- d) It exits with an error whose hint says to raise `ai.max_tool_iterations`

> **Explanation:** `atmos ai ask` never prints a blank answer: an empty result is an error, and a Claude Code run
> that hits its turn limit is reported with a hint to raise `ai.providers.claude-code.max_turns`. Atmos does not
> retry on its own. `ai.max_tool_iterations` caps the tool loop that Atmos runs for API providers; Claude Code's own
> loop is limited by its `max_turns`.

---

### Question 19
<!-- objective: 5.3 -->

A developer sets `ai.default_provider: opencode` in a project whose `mcp.servers` declares two stdio servers. The
repository also holds a hand-tuned `opencode.json`. How does `atmos ai ask` hand the two servers to opencode?

- a) It adds them to the project `opencode.json` and restores the file from a backup after the run
- **b) It writes a temporary config named by `OPENCODE_CONFIG` and removes it after the run** <-
- c) It writes them into the user's global opencode config, replacing the MCP entries found there
- d) It passes each server to opencode as a separate `--mcp` argument on the command line

> **Explanation:** With a CLI provider, Atmos passes the configured servers to the CLI tool instead of starting them
> itself. For opencode it writes a temporary config file, points the opencode process at it through
> `OPENCODE_CONFIG` (opencode deep-merges it with its own config) and deletes it after each run, so `opencode.json`
> is never modified. Atmos does not edit the project or global opencode config and does not pass servers as
> command-line flags.

---

### Question 20
<!-- objective: 6.2 -->

A developer edits `atmos.yaml` in an editor connected to the Atmos language server and uses a field that the JSON
Schema marks `deprecated: true`. How does the language server report it?

- a) As an error that blocks saving the file until the field is replaced
- b) It accepts the field silently, because deprecated fields still work
- c) As an error, with a replacement taken from an `lsp` setting in `atmos.yaml`
- **d) As a warning, with migration guidance when the schema names a replacement** <-

> **Explanation:** Deprecated fields are published as warning-severity diagnostics, never as errors, and include
> migration guidance when the schema provides an `x-atmos-replacement` hint. Schema violations remain errors. The
> language server reports problems but never blocks a save, a warning is published rather than nothing, and the
> replacement hint comes from the schema, not from `atmos.yaml`.

---

### Question 21
<!-- objective: 1.2 -->

A security team wants no AI service API keys or tokens to manage. Which THREE providers need none? (Select THREE)

- **a) `ollama`, with a model server running locally** <-
- b) `github`, calling GitHub Models from a workstation
- **c) `bedrock`, with credentials from the AWS SDK chain** <-
- d) `openrouter`, routing requests to many hosted models
- **e) `claude-code`, using the developer's existing Claude login** <-
- f) `gemini`, the Gemini API provider used with a personal Google account

> **Explanation:** Ollama runs locally with no authentication, Bedrock authenticates with AWS credentials from the
> standard AWS SDK chain instead of an API key, and the `claude-code` CLI provider uses the subscription login of
> the `claude` CLI. GitHub Models needs a GitHub token, OpenRouter needs an OpenRouter API key, and the `gemini` API
> provider needs a Gemini API key; the keyless Google-account option is the separate `gemini-cli` provider.

---

### Question 22
<!-- objective: 2.2 -->

In `atmos ai chat`, which key switches the active AI skill without leaving the chat?

- **a) `Ctrl+A`** <-
- b) `Ctrl+P`
- c) `Ctrl+L`
- d) `Ctrl+N`

> **Explanation:** `Ctrl+A` opens the skill picker. `Ctrl+P` switches the AI provider, `Ctrl+L` opens the session
> picker, and `Ctrl+N` creates a new session.

---

### Question 23
<!-- objective: 4.1 -->

A team enables the Atmos MCP server and AI in a new repository. Its only stack manifest imports a catalog file that
does not exist yet. What happens when a client launches `atmos mcp start`?

- a) It exits with "no stacks found", because the server loads every stack at startup
- b) It refuses to start until the `--stack` flag names a stack that exists
- **c) It starts, and an error appears only when a tool that needs stacks is called** <-
- d) It starts with no tools registered until a valid stack manifest exists

> **Explanation:** `atmos mcp start` loads only the base Atmos configuration at startup; stack manifests are loaded
> lazily by the tools that need them. The server therefore starts before stacks exist or while imports are broken,
> and the error surfaces in the tool call. The command takes no `--stack` flag, and tool registration does not
> depend on stacks.

---

### Question 24
<!-- objective: 4.2 -->

Through the Atmos MCP server, an assistant must answer "which components break if we change `vpc` in
`prod-use1`?". Which tool call fits?

- a) `atmos_describe_dependents` with `component: vpc` only, since every stack is searched
- **b) `atmos_describe_dependents` with `component: vpc` and `stack: prod-use1`** <-
- c) `atmos_list_values` with `component: vpc` and `stack: prod-use1`
- d) `atmos_list_components` with `stack: prod-use1`, to list each component's dependents

> **Explanation:** `atmos_describe_dependents` is the blast-radius tool, and it requires both the component and the
> stack it belongs to; it then lists dependents in any stack. `atmos_list_values` compares one component's values
> across stacks, and `atmos_list_components` lists unique component names without dependency information.

---

### Question 25
<!-- objective: 4.2 -->

An MCP client calls an Atmos tool with a stack name that does not exist, and the tool fails. What does the Atmos MCP
server send back?

- a) A JSON-RPC protocol error, after which the client must reconnect to the server
- b) A result marked as successful, with the failure described inside the output
- c) Nothing: the server process exits and the client sees the connection drop
- **d) A tool result marked `isError: true` with the error text, and the session stays open** <-

> **Explanation:** The server turns a failed tool call into a normal tool result with `isError: true` whose text
> carries the output and the error, so the client can show it and keep using the server. A failure is not reported
> as success, and the server neither drops the connection nor returns a protocol error.

---

### Question 26
<!-- objective: 6.1 fixture: q0026 -->

Each option below is the only entry under `ai.skills` in `atmos.yaml`. With which TWO does every Atmos command,
including `atmos describe config` and `atmos validate stacks`, fail with `invalid skill source`? (Select TWO)

- **a) `platform: {source: ./platform-skills, clients: [claude-code], system_prompt: "You check stack layouts."}`** <-
- b) `upstream: {source: cloudposse/atmos, kind: marketplace, plugins: [atmos], ref: v1.230.0, scope: user}`
- c) `auditor: {display_name: Auditor, description: Audits stack changes, system_prompt: "You audit stack changes."}`
- **d) `auditor: {display_name: Auditor, description: Audits stack changes, system_prompt: "You audit.", clients: [claude-code]}`** <-
- e) `platform: {source: ./platform-skills, clients: [claude-code]}`

> **Explanation:** A skill entry is either a declarative source or an inline skill. An entry that mixes `source`
> with an inline field such as `system_prompt` fails config loading, and so does an inline entry that uses a
> source-only field such as `clients` without `source`. A marketplace source with `kind`, `plugins`, `ref` and
> `scope`, a plain inline skill, and a local source with `clients` all load normally.

---

### Question 27
<!-- objective: 1.2 -->

A developer installed Claude Code at `/opt/tools/claude`, which is not on `PATH`, and also has `codex` on `PATH`.
`atmos.yaml` sets `ai.enabled: true` and `ai.providers.claude-code.binary: /opt/tools/claude`, with no
`default_provider`. Which change makes `atmos ai ask` use Claude Code?

- a) None, because auto-detection also checks every configured `binary` path
- b) Removing `codex` from `PATH`, so that detection falls back to the configured `binary`
- **c) Setting `default_provider: claude-code`, so Atmos runs the configured `binary`** <-
- d) Setting `binary: ""` under `providers.codex-cli`, which turns Codex detection off

> **Explanation:** Auto-detection only looks up each CLI's default binary name on `PATH`, so here it finds `codex`
> first; a configured `binary` is used to run the tool but never consulted during detection. Setting
> `default_provider: claude-code` selects the provider explicitly, and the client then runs the configured binary.
> Without `codex`, detection would fall through to another CLI or to `anthropic`, never to `binary`, and an empty
> `binary` for another provider does not affect detection.

---

### Question 28
<!-- objective: 4.3 fixture: q0028 -->

Which statement about the scope of `atmos mcp install` is true?

- a) `--global` writes a system-wide client config that applies to every user of the machine
- b) Without `--scope` or `--global`, a CI run fails and asks for a scope to be passed
- **c) Without `--scope` or `--global`, a CI run or `--yes` falls back to the project scope** <-
- d) The default scope is `user`, so project files change only with `--scope project`

> **Explanation:** `--scope` defaults to `project`, and `-g`/`--global` is an alias for `--scope user`, the user's
> own client config; system and managed scopes are rejected. When neither flag is given, an interactive terminal
> prompts for the scope, while `--yes`, a non-TTY session or CI falls back to `project` without asking.

---

### Question 29
<!-- objective: 1.2 -->

A team signs in to `gemini-cli` with personal Google accounts. It now needs the AI to call MCP servers through a
CLI provider that uses an existing subscription. What should the team do?

- a) Move the Google accounts to a paid tier, which unblocks MCP for `gemini-cli`
- **b) Switch to `claude-code`, `codex-cli`, `copilot-cli` or `opencode`, which support MCP** <-
- c) Set `full_auto: true` under `providers.gemini-cli` so that Gemini CLI accepts MCP tools
- d) Fix the permissions of `.gemini/settings.json`, which Atmos failed to write

> **Explanation:** Gemini CLI blocks MCP for all personal Google accounts whatever the subscription tier; this is a
> server-side Google restriction, so `gemini-cli` stays useful only for prompt-only work. The Claude Code, Codex,
> Copilot and opencode CLI providers have full MCP support. `full_auto` applies only to Codex, Copilot and opencode,
> and the block has nothing to do with the settings file Atmos writes.

---

### Question 30
<!-- objective: 3.2 -->

`atmos ai ask` runs with an API provider, `ai.tools.enabled: true` and no `allowed`, `restricted` or `blocked`
lists. `atmos_config_set` requires confirmation by default. Which TWO changes let it run without a prompt?
(Select TWO)

- **a) `ai.tools.mode: allow`** <-
- **b) `ai.tools.mode: yolo`** <-
- c) `ai.tools.mode: require_confirmation` plus `atmos_config_set` in `ai.providers.claude-code.allowed_tools`
- d) Leaving `ai.tools.mode` unset while `ai.tools.enabled` stays `true`
- e) `ai.tools.mode: require_confirmation` plus `atmos_config_set` under `ai.tools.restricted`

> **Explanation:** `allow` runs tools that need confirmation without a prompt, and `yolo` skips every permission check.
> An unset mode resolves to `require_confirmation`, which prompts, and a restricted tool always prompts in that mode.
> `ai.providers.claude-code.allowed_tools` is passed only to the Claude Code CLI; the tool loop that Atmos runs for
> API providers never reads it.

---

### Question 31
<!-- objective: 4.3 -->

A project's Claude Code config already holds MCP server entries. The team runs
`atmos mcp install --client claude-code` again for the servers in `mcp.servers`. Which THREE statements are true?
(Select THREE)

- **a) An entry identical to the one Atmos would write is reported as already configured and left alone** <-
- **b) With `--force`, an entry that differs is overwritten without a prompt and reported as updated** <-
- **c) With `--dry-run`, no file is written, and the output reads "Would add" or "Would update"** <-
- d) With `--scope user`, each entry is written to the user-level config and to the project config as well
- e) An entry that differs is merged field by field with the existing one, so extra keys are kept in place
- f) With `--gitignore --scope user`, the user-level client config file is added to the project `.gitignore`

> **Explanation:** An unchanged entry is reported as already configured and nothing is written for it, `--force`
> overwrites a different entry without prompting, and `--dry-run` only reports what would be added or updated.
> The user scope writes only the client's user-level config, entries are replaced or skipped as a whole, never
> merged, and `.gitignore` is updated only for project scope.

---

### Question 32
<!-- objective: 2.3 -->

A cost script reads this part of the `atmos ai exec --format json` output:

```json
"tokens": {"prompt": 5200, "completion": 640, "total": 5840, "cached": 4100}
```

How many input tokens did the run use?

- a) 9300, because `cached` tokens are added to `prompt` to get the input total
- **b) 5200, because `prompt` already includes the tokens read from the cache** <-
- c) 1100, because `prompt` minus `cached` is the input that was actually sent
- d) 5840, because `total` counts only the input tokens of the run

> **Explanation:** `tokens.prompt` counts every input token, including tokens read from and written to the prompt
> cache. `tokens.cached` and `tokens.cache_creation` are parts of `prompt`, not additions to it, and are left out of
> the output when zero. `total` is prompt plus completion.

---

### Question 33
<!-- objective: 1.3 -->

A team wants the AI to know its naming patterns, common commands and conventions, written and reviewed by the team
itself, with little privacy risk. Which mechanism fits best?

- a) `ai.send_context: true`, which sends the team's conventions along with each request
- b) Context sharing, because it is the lower-risk way to share knowledge about a project
- c) Context sharing, because it refreshes the conventions from the stack files automatically
- **d) Project instructions in a Markdown file that the team updates by hand** <-

> **Explanation:** Project instructions carry small, high-level knowledge such as naming patterns and team
> conventions; the team controls and updates the content manually, so the privacy risk is low. Context sharing sends
> the actual stack files for deep analysis of specific configurations, is larger and carries more risk because stack
> files may contain secrets. The docs recommend enabling both.

---

### Question 34
<!-- objective: 4.3 -->

A team deleted `old-metrics` from `mcp.servers` in `atmos.yaml`, but the entry is still in its Claude Code project
config. Which command removes it from the client config?

- a) `atmos mcp uninstall`, because with no names it removes every entry Atmos ever installed
- **b) `atmos mcp uninstall old-metrics`, naming the server explicitly** <-
- c) `atmos mcp remove old-metrics`, which deletes it from `atmos.yaml` and from client configs
- d) `atmos mcp install --force`, which rewrites the client config to match `atmos.yaml` exactly

> **Explanation:** `atmos mcp uninstall` edits only client config files; with no names it removes the servers
> currently declared in `mcp.servers`, so a server already deleted from `atmos.yaml` must be named, and an explicit
> name is removed even when it is no longer declared. `atmos mcp remove` edits only `atmos.yaml`, and `install`
> adds or replaces entries without deleting others.

---

### Question 35
<!-- objective: 2.4 -->

`atmos.yaml` has no `ai` section. A developer runs `atmos describe stacks --ai`. What happens?

- a) The stacks are printed, and the analysis is skipped with a warning about the `ai` section
- b) The stacks are printed, and `--ai` turns on `ai.enabled` for this one run
- **c) The command fails before it runs, with "AI features are not enabled" and no stacks output** <-
- d) The stacks are printed with exit code 0, because `--ai` problems never change the exit code

> **Explanation:** With `--ai`, Atmos checks that `ai.enabled` is `true` before the command runs, so the command
> produces no output and fails with "AI features are not enabled" and a hint showing an `ai` block. The flag does
> not enable AI by itself, and the analysis is not skipped with a warning. Only help requests are exempt.

---

### Question 36
<!-- objective: 2.4 -->

AI is configured, and `atmos terraform plan vpc -s dev --ai` fails because of an invalid variable. What does the
user get?

- **a) The error first, then the AI analysis with fix steps, and the plan's own nonzero exit code** <-
- b) Only the AI analysis, which replaces the error text, and the exit code 0
- c) The error and exit code only, because `--ai` analyzes successful output only
- d) The AI analysis first, then the error, and exit code 0 since the analysis worked

> **Explanation:** When the command fails, Atmos prints the error first, then the AI analysis with an explanation
> and fix steps, and exits with the command's own exit code; `--ai` never changes the exit status. Failed commands
> are analyzed too. If the analysis itself fails after a successful command, Atmos reports the analysis failure and
> the command still exits 0.

---

### Question 37
<!-- objective: 1.3 -->

A company keeps one shared AI rules file at `/srv/platform/ai/rules.md`, outside every repository. How can a project
use it as its project instructions?

- a) Set `ai.instructions.file` to it, but only after renaming the file to `ATMOS.md`
- **b) Set `ai.instructions.file: /srv/platform/ai/rules.md` and `ai.instructions.enabled: true`** <-
- c) Leave `instructions.file` unset, because Atmos searches parent folders and the home folder
- d) Use a relative path such as `../../srv/platform/ai/rules.md`, since absolute paths are rejected

> **Explanation:** `ai.instructions.file` can be any Markdown path, relative to the project root or absolute, so a
> shared file outside the repository works and does not have to be named `ATMOS.md`. Atmos reads only that one path:
> it does not search parent folders or the home folder, and a missing file is skipped.

---

### Question 38
<!-- objective: 3.3 -->

A regulated team must keep its infrastructure configuration from reaching third-party AI services. Which choice do
the provider docs point to?

- a) `anthropic`, because API requests stay inside the team's own cloud account
- b) `gemini-cli` with a personal Google account, because prompts are processed locally
- **c) `ollama`, or `bedrock` and `azureopenai` in the team's own cloud account** <-
- d) `github`, because GitHub Models keeps prompts inside the team's repository

> **Explanation:** For sensitive data the docs point to Ollama, where all processing stays on your machine, or to
> the enterprise providers Bedrock and Azure OpenAI, where data stays in your own AWS or Azure region and account.
> The cloud API providers, Gemini CLI and GitHub Models send prompts to the provider's service.

---

### Question 39
<!-- objective: 2.5 -->

An automation script runs `result = atmos.ai("exec", "Summarize drift", output = "capture")` and then reads
`result.exit_code`. The `exec` command fails. What happens?

- **a) The call raises an error that names the command and exit code, and the script ends** <-
- b) `result.exit_code` holds the nonzero code, because `check` defaults to `False`
- c) It returns a result with `exit_code` set, as `check = True` only logs failures
- d) The script continues with an empty `stdout`, since capture hides the failure

> **Explanation:** `atmos.ai` defaults to `check = True`, so a nonzero exit code raises an error that names the
> command and its exit code and ends the script before the next line runs. Pass `check = False` to get the result
> back and branch on `result.exit_code`, `stdout`, `stderr` or `data`. The output mode controls display, not error
> handling.

---

### Question 40
<!-- objective: 4.4 -->

Claude Desktop reports "command not found" for the Atmos MCP server, although `atmos` runs fine in the developer's
terminal. What do the troubleshooting docs recommend?

- a) Add `atmos` to the entry's `args` list so that the client can find the binary
- b) Set `ATMOS_BASE_PATH` to the folder that contains the `atmos` binary
- c) Re-run `atmos mcp install --force` so that the client entry gets the shell `PATH`
- **d) Put the full path from `which atmos` in the entry's `command`, then restart the client** <-

> **Explanation:** The docs fix this with the full path to the binary in the entry's `command` (find it with
> `which atmos`), followed by a full quit and reopen of the client. `args` are
> passed to the command, `ATMOS_BASE_PATH` sets the project base path rather than the executable, and `install`
> writes the same `command: atmos` taken from `mcp.servers`.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | b | 11 | d | 21 | a,c,e | 31 | a,b,c |
| 2 | a | 12 | d | 22 | a | 32 | b |
| 3 | d | 13 | a | 23 | c | 33 | d |
| 4 | b,d | 14 | a | 24 | b | 34 | b |
| 5 | c | 15 | c | 25 | d | 35 | c |
| 6 | a,d | 16 | c | 26 | a,d | 36 | a |
| 7 | a | 17 | b | 27 | c | 37 | b |
| 8 | d | 18 | a | 28 | c | 38 | c |
| 9 | b | 19 | b | 29 | b | 39 | a |
| 10 | a | 20 | d | 30 | a,b | 40 | d |

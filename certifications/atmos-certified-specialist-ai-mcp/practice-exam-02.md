# Atmos Certified Specialist - AI & MCP (ACS-AI-001) - Practice Exam 2 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 4.1 fixture: q0041 -->

A platform team wants the Atmos MCP server to listen over HTTP on port 3000, so they add this to `atmos.yaml`:

```yaml
ai:
  enabled: true
mcp:
  enabled: true
  transport: http
  port: 3000
```

`atmos validate schema` passes. What happens when an AI client runs `atmos mcp start` with no flags?

- a) The server listens over HTTP on port 3000, because the `mcp` section sets the defaults of `atmos mcp start`
- b) The command exits with an error, because `transport` and `port` are unknown keys in the `mcp` section
- **c) The server starts on stdio; the two keys are dropped, and HTTP needs `--transport http --port 3000`** <-
- d) The server listens over HTTP on port 8080, because only `transport` is read and the port keeps its default

> **Explanation:** The `mcp` section of `atmos.yaml` holds only `enabled`, `servers` and `routing`, so `transport` and
> `port` are silently dropped and `describe config` does not show them. The transport, host and port of the server
> come only from the `atmos mcp start` flags, whose transport defaults to stdio. Schema validation accepts the extra
> keys, so the command does not fail, and neither the port nor the transport is read from the file.

---

### Question 2
<!-- objective: 2.1 fixture: q0042 -->

`atmos.yaml` sets `ai.default_provider: anthropic`, and an `openai` provider is configured as well. A developer
wants one prompt answered by OpenAI from the command line, without editing `atmos.yaml`. Which command does it?

- a) `atmos ai ask --provider openai "Which stacks deploy the vpc component?"`
- b) `atmos ai ask -p openai "Which stacks deploy the vpc component?"`
- c) `ATMOS_AI_PROVIDER=openai atmos ai ask "Which stacks deploy the vpc component?"`
- **d) `atmos ai exec --provider openai "Which stacks deploy the vpc component?"`** <-

> **Explanation:** A per-run provider override exists only on `atmos ai exec`, as `--provider` or `-p`, with the
> `ATMOS_AI_PROVIDER` environment variable bound to that flag. `atmos ai ask` always uses `ai.default_provider`: it
> rejects `--provider` as an unknown flag, its only shorthand is `-s` for `--session`, and it does not read
> `ATMOS_AI_PROVIDER`.

---

### Question 3
<!-- objective: 2.2 -->

In `atmos ai chat`, a user has already sent three messages. They type half of a new question, do not send it, press
Up twice and then press Down three times. What does the input box show now?

- a) An empty input, because moving Down past the newest entry clears the box
- b) The newest message they sent, because Down stops at the last history entry
- c) The latest AI answer, because Up and Down scroll through the conversation
- **d) The half-written question, because moving Down past the newest entry restores it** <-

> **Explanation:** Up and Down walk through the messages the user sent, like shell history: Up starts with the most
> recent one, and moving Down past the newest entry puts back the text that was typed but not sent. Here the second
> Down press goes past the newest entry and restores the draft, and the third press changes nothing. The keys do not
> scroll AI answers, do not clear the input and do not stop on the last sent message.

---

### Question 4
<!-- objective: 2.2 fixture: q0044 -->

A developer runs `atmos ai chat "what stacks do we have?"`, expecting the chat to open with that question already
sent. What happens?

- a) The chat opens and sends the argument as its first message
- **b) The command fails with an unknown command error for the argument** <-
- c) The chat opens a new session named after the argument
- d) The chat opens with the argument typed in, waiting for Enter

> **Explanation:** `atmos ai chat` takes no positional arguments, so the text is rejected as an unknown command and
> the command exits with an error. Questions are typed inside the chat interface, a session is chosen with
> `--session`, and a one-shot question passed as an argument is the job of `atmos ai ask`.

---

### Question 5
<!-- objective: 1.1 -->

`atmos.yaml` sets `ai.default_provider: claude-code` and does not set `ai.timeout_seconds`. During `atmos ai ask`,
Claude Code requests a `Bash` command, and the Atmos approval prompt waits four minutes before the user approves it.
How does the timeout treat this run?

- a) The run times out at the prompt, because the 60-second default counts wall-clock time
- **b) The 60-second default counts only the AI's working time, not the four minutes at the prompt** <-
- c) No limit applies, because `ai.timeout_seconds` is unlimited unless it is set explicitly
- d) The run uses the `--timeout` flag of `atmos ai ask`, which defaults to 300 seconds

> **Explanation:** `ai.timeout_seconds` defaults to 60, and with the `claude-code` provider it counts the time the AI
> spends working; time spent waiting at an approval prompt does not count. A timeout or cancel ends the provider and
> its child processes. The default is not unlimited, the waiting time is not counted, and `atmos ai ask` has no
> `--timeout` flag.

---

### Question 6
<!-- objective: 2.3 fixture: q0046 -->

A CI job runs `atmos ai exec "Summarize the prod stack" --no-tools`, and the answer shows that the model never saw
any stack configuration. Which change makes exec put stack context in front of the prompt?

- a) Adding `--session prod`, which loads the stack files saved with that session
- **b) Adding `--context` to the command, or setting `ATMOS_AI_CONTEXT=true`** <-
- c) Removing `--no-tools`, because exec adds stack context whenever tools are on
- d) Switching to `atmos ai ask --context`, the flag that adds stack files to ask

> **Explanation:** `atmos ai exec` prepends stack context only when its `--context` flag (or `ATMOS_AI_CONTEXT`) is
> set. A session stores conversation messages, not stack files, and enabling tools lets the model call tools but
> does not prepend context. `atmos ai ask` has no `--context` flag.

---

### Question 7
<!-- objective: 2.4 -->

A CI job exports `ATMOS_SKILL=atmos-terraform` at the job level, so that a later step can run
`atmos terraform plan vpc -s prod --ai`. An earlier step runs `atmos validate stacks` without `--ai` and without
`ATMOS_AI`. What happens to that earlier step?

- a) It runs with AI analysis, because selecting a skill turns on `--ai`
- b) It runs without analysis, because the skill is ignored when AI is off
- c) It runs without analysis and prints a warning that the skill was ignored
- **d) It fails before running, because a skill selection requires AI analysis** <-

> **Explanation:** `--skill` and `ATMOS_SKILL` require `--ai` (or `ATMOS_AI`); without it every non-help command
> fails up front with the "--skill flag requires --ai" error, and `--ai=false` counts as AI being off. A skill does
> not switch AI analysis on, and it is neither silently ignored nor reduced to a warning. Set `ATMOS_SKILL` only on
> the step that also enables AI analysis.

---

### Question 8
<!-- objective: 6.1 -->

A team installed the bundled `atmos-terraform` skill months ago. They now upgrade the `atmos` binary to a release
that ships newer content for that skill. What must they run to get the new content into their installed copy?

- a) Nothing, because installed skills are read from the binary each time they load
- b) `atmos ai skill sync --frozen`, which refreshes bundled skills to the binary version
- **c) `atmos ai skill update atmos-terraform`, or `atmos ai skill update` for all of them** <-
- d) `atmos version track update`, which moves every installed skill to the new catalog

> **Explanation:** Installing a skill copies its content at that moment, so upgrading the binary alone does not
> refresh it; `atmos ai skill update` brings bundled skills to the version shipped in the running binary, for one name
> or for every installed one. `sync --frozen` installs declared sources only from matching locks, and
> `atmos version track update` advances the locked versions of a version track.

---

### Question 9
<!-- objective: 3.1 -->

During `atmos ai chat` with `ai.tools.enabled: true`, the AI must change the `default` of the `instance_type`
variable in `components/terraform/app/variables.tf`, addressing it by its HCL path and keeping the file's comments and
formatting. Which tool is built for this edit?

- **a) `atmos_terraform_component_hcl_edit`** <-
- b) `write_component_file`
- c) `atmos_terraform_component_hcl_get`
- d) `atmos_stack_config_set`

> **Explanation:** `atmos_terraform_component_hcl_edit` makes a structural edit through an hcledit-style HCL address
> and preserves comments and formatting. Its counterpart `atmos_terraform_component_hcl_get` only reads a value or
> block. `write_component_file` writes or rewrites file content without an HCL address, and
> `atmos_stack_config_set` changes values in stack manifests, not Terraform files.

---

### Question 10
<!-- objective: 4.1 fixture: q0050 -->

The base `atmos.yaml` enables AI but does not set `mcp.enabled`. The team wants the Atmos MCP server enabled only
when their AI client starts it, so they add `profiles/assistant/atmos.yaml` containing `mcp.enabled: true`. How
should the client's server entry for `atmos mcp start` select it?

- **a) With `"env": {"ATMOS_PROFILE": "assistant"}` in the entry that runs `atmos mcp start`** <-
- b) It cannot: profiles never change the `mcp` section, so `mcp.enabled` belongs in the base file
- c) By listing `assistant` under `mcp.servers`, so that the server loads that profile at startup
- d) By adding `profiles.default: assistant` to the base `atmos.yaml`, so the server picks it up

> **Explanation:** A profile merges over the base configuration like any other config file, so it can turn on
> `mcp.enabled`, and `ATMOS_PROFILE` (or `--profile=assistant` in the args) selects it for that one process. Profiles
> do change the `mcp` section, as `describe config --profile=assistant` shows. `mcp.servers` lists external servers,
> not profiles, and `profiles.default` would activate the profile for every Atmos command, not only the server.

---

### Question 11
<!-- objective: 1.1 fixture: q0051 -->

`atmos.yaml` has no `ai` section. To use AI only in the dev stack, a team adds this to `stacks/deploy/dev.yaml`:

```yaml
vars:
  stage: dev
ai:
  enabled: true
  default_provider: openai
```

What is the result?

- a) AI is enabled for the commands that target the dev stack, such as `-s dev`
- **b) The block is ignored: `atmos validate stacks` passes and AI stays disabled** <-
- c) `atmos validate stacks` fails, because `ai` is not a valid manifest section
- d) The block deep-merges over `atmos.yaml`, the same way stack `settings` do

> **Explanation:** The `ai` section is Atmos CLI configuration, read from `atmos.yaml` and the files merged into it
> such as imports, `.atmos.d/` fragments and profiles, never from stack manifests. The block in the manifest is
> ignored, stack validation still passes and `describe config` shows no AI setting. Per-environment AI settings
> belong in profiles.

---

### Question 12
<!-- objective: 1.2 -->

A team runs Atmos AI on an EKS pod that has an IAM role allowing Amazon Bedrock in `eu-west-1`. How should the
`ai.providers.bedrock` entry be configured?

- a) `base_url` set to the Bedrock runtime endpoint URL for `eu-west-1`, and no `api_key`
- b) `base_url: eu-west-1`, with `api_key` set to the AWS secret access key of the role
- **c) `base_url: eu-west-1` and no `api_key`, as credentials come from the AWS SDK chain** <-
- d) No `base_url`, because Bedrock always takes its region from the `AWS_REGION` variable

> **Explanation:** For the `bedrock` provider, `base_url` holds the AWS region, and the region is `us-east-1` when it
> is unset. There is no API key: authentication uses the AWS SDK credential chain, such as environment keys,
> `AWS_PROFILE` or an IAM role. An endpoint URL is not a region, an `api_key` is not read, and leaving `base_url` out
> gives `us-east-1` rather than the `AWS_REGION` value.

---

### Question 13
<!-- objective: 5.1 -->

`atmos.yaml` sets `mcp.enabled: false`. A CI script runs `atmos mcp add self --yes`. What happens?

- a) `--yes` confirms the enable prompt, so `mcp.enabled: true` is written and the entry added
- b) The `self` entry is added anyway, and it fails only later when a client starts the server
- **c) Nothing is written; the command fails with a hint to run `atmos config set mcp.enabled true`** <-
- d) The entry is written with `enabled: false` and is skipped until MCP is switched on later

> **Explanation:** The `self` preset runs `atmos mcp start`, so `atmos mcp add` checks `mcp.enabled` before writing
> anything. Only in an interactive terminal does it offer to enable it; with `--yes`, without a TTY or in CI it
> returns the not-enabled error with the `atmos config set` hint. It never writes an entry that would fail later, and
> `--yes` does not auto-confirm this change.

---

### Question 14
<!-- objective: 3.1 -->

In `atmos ai chat` with `ai.tools.enabled: true`, a user asks the AI to run a Terraform plan for the `vpc` component
in the `prod` stack. Which tool call can do this?

- a) `atmos_describe_component` with `component: vpc` and `stack: prod`, which includes a plan
- b) `atmos_terraform_plan` with `component: vpc` and `stack: prod`
- c) `atmos_validate_component` for `vpc` in `prod`, which runs a plan to validate it
- **d) `execute_atmos_command` with `command: "terraform plan vpc -s prod"`** <-

> **Explanation:** There is no dedicated plan tool, so the AI uses `execute_atmos_command`, which takes the command
> without the `atmos` prefix and is meant only for commands that have no dedicated tool. Describing a component
> returns its configuration, not a plan, and validating a component checks it against JSON Schema or OPA policies.
> The Terraform tools only read and edit component files.

---

### Question 15
<!-- objective: 2.4 -->

Both skills are installed. A developer runs
`atmos terraform plan vpc -s prod --ai --skill atmos-terraform --skill atmos-stacks`. How does Atmos use the skills
in the analysis?

- **a) It loads both and puts their prompts, in that order, before the analysis instructions** <-
- b) It loads only `atmos-stacks`, because the last value of a repeated string flag wins
- c) It loads both and appends their prompts after the analysis instructions
- d) It fails, because several skills must be given comma-separated in `ATMOS_SKILL`

> **Explanation:** Every value of every `--skill` flag is split on commas and collected, so the repeated form equals
> `--skill atmos-terraform,atmos-stacks`. Each skill's system prompt is loaded and the prompts are placed, in the
> given order, before the analysis system prompt. A repeated `--skill` does not keep only the last value, the skill
> prompts do not come after the instructions, and the comma form is not limited to `ATMOS_SKILL`.

---

### Question 16
<!-- objective: 1.2 -->

`atmos.yaml` sets `ai.enabled: true` and `ai.default_provider: claude-code`, and it also configures
`ai.providers.anthropic` with an `api_key`. The CI runner does not have the `claude` binary. What happens when the job runs `atmos ai exec "Check the vpc"`?

- **a) It fails with a "CLI provider binary not found" error and an install hint** <-
- b) Atmos falls back to `anthropic`, because that provider has an API key configured
- c) Atmos downloads and installs Claude Code on first use, then runs the prompt
- d) The prompt runs without AI, and exec prints an empty result with exit code 0

> **Explanation:** Atmos never installs or logs in to CLI tools; it expects `claude` to be installed and authenticated
> already. An explicitly configured provider is used as is, so a missing binary is an error; the fallback to
> `anthropic` exists only for auto-detection when `default_provider` is empty or `auto`. For this reason CI pipelines
> usually use API providers, which authenticate with a key.

---

### Question 17
<!-- objective: 4.1 -->

Which TWO statements about the stdio transport of `atmos mcp start` are correct? (Select TWO)

- **a) The AI client launches `atmos mcp start` as its own subprocess and talks to it over stdin and stdout** <-
- b) Several AI clients can connect to one running stdio server, as long as they use the same project
- **c) It opens no network port, so it needs no firewall or proxy setup** <-
- d) It still binds `--host` and `--port` on localhost so that clients can reach a `/health` endpoint
- e) It is the transport the docs recommend for a shared server that CI jobs and remote users reach

> **Explanation:** With stdio, the client spawns the server as a subprocess and exchanges messages over its standard
> streams, so no port is opened and there is no network exposure. A stdio server serves exactly one client; shared
> servers, remote access and CI/CD call for the http transport. `--host` and `--port` apply only to http, which is
> also the only transport with the `/health` endpoint.

---

### Question 18
<!-- objective: 3.2 -->

A nightly job runs `atmos ai exec` with `default_provider: claude-code` and several `mcp.servers` configured. Before
an Atmos upgrade, Claude's tool calls never prompted; after it, the job fails when a tool needs approval. What
explains this, and what is the fix?

- a) The servers in `mcp.servers` still pre-approve every Claude tool, so the cause is a missing provider API key
- **b) Atmos no longer starts Claude with `--dangerously-skip-permissions`; set `ai.tools.mode: allow` or `allowed_tools`** <-
- c) Only `atmos ai chat` sends tool approvals through Atmos, so the job should run the prompt with chat
- d) The upgrade made `ai.tools.enabled: true` required, and setting it restores the old auto-approval

> **Explanation:** Atmos used to pass `--dangerously-skip-permissions` to Claude Code when MCP servers were configured.
> `atmos ai chat`, `ask` and `exec` now attach the Atmos approver, so MCP tool calls and the built-in calls Claude asks
> about go through the Atmos permission system and prompt unless allowed. Unattended jobs need an explicit policy,
> such as `ai.tools.mode: allow` or tools listed in `ai.providers.claude-code.allowed_tools`. The change covers exec
> and ask as well as chat, no API key is involved, and `ai.tools.enabled` controls only Atmos's own tools, not
> Claude's approvals.

---

### Question 19
<!-- objective: 4.2 -->

An AI client calls the `execute_atmos_command` tool of the Atmos MCP server with
`command: "list stacks | grep prod"`. An older `atmos` binary is first on the client's PATH. Which statement is
correct?

- a) The tool looks up `atmos` on PATH for each call, so the older binary runs the command
- b) The tool runs the command through `sh -c`, so the pipe filters the list of stacks
- c) The tool runs the command in the client's current directory, not the Atmos base path
- **d) The tool runs the binary serving MCP without a shell, so `|` and `grep` are plain arguments** <-

> **Explanation:** `execute_atmos_command` runs the same Atmos executable that is serving MCP, in the Atmos base path,
> after splitting the command on whitespace. No shell is involved, so pipes, `&&` and quoted values with spaces do
> not work, and the older binary on PATH is never used. The working directory is the base path, not the client's
> directory.

---

### Question 20
<!-- objective: 5.1 fixture: q0060 -->

Last month a developer ran `atmos mcp add` with `--name aws-docs --install`, which also wrote the server into Claude
Code's `.mcp.json`. Today they run `atmos mcp remove aws-docs --yes`. What is the state afterwards?

- **a) `aws-docs` is gone from `atmos.yaml` but stays in `.mcp.json` until `atmos mcp uninstall aws-docs`** <-
- b) `aws-docs` is removed from `atmos.yaml` and from every AI client config it was installed into
- c) `aws-docs` is removed only from `.mcp.json`, because remove edits client configs, not `atmos.yaml`
- d) The command fails, because an installed server must be uninstalled before it can be removed

> **Explanation:** `atmos mcp add` and `atmos mcp remove` edit only Atmos configuration; `add --install` additionally
> pushes the server to detected clients. After a remove, Atmos prints a reminder and the client entry stays until
> `atmos mcp uninstall` removes it. Remove does not touch client files, and it does not require an uninstall first.

---

### Question 21
<!-- objective: 4.3 -->

A developer hand-writes `.vscode/mcp.json` for the Atmos server by copying a working Cursor configuration, and VS
Code does not show the server. Which difference is the most likely cause?

- a) VS Code reads MCP servers from `.mcp.json` at the project root, not from `.vscode/mcp.json`
- b) VS Code needs `"transport": "http"` in the entry, because it cannot start stdio servers
- c) VS Code requires the absolute path of the `atmos` binary in `command`, not the bare name
- **d) VS Code keeps servers under a `servers` key, while Cursor uses `mcpServers`** <-

> **Explanation:** VS Code's project file `.vscode/mcp.json` lists servers under `servers`, with `"type": "stdio"`
> and a `cwd` in the docs example, while Claude Desktop, Cursor and Windsurf use `mcpServers`; this is why
> `atmos mcp install --client vscode` writes the `servers` key. `.mcp.json` at the root is the Claude Code file, VS
> Code starts stdio servers, and the docs example uses the bare `atmos` command.

---

### Question 22
<!-- objective: 4.3 fixture: q0062 -->

A setup script without a terminal runs `atmos mcp install --client claude-desktop` from the project root, with no
`--scope` or `--global` flag. What happens?

- a) Atmos writes `claude_desktop_config.json` into the repository root for the app to pick up
- **b) It fails, because Claude Desktop supports only user scope; rerun with `--global`** <-
- c) It switches to the user scope by itself and writes the user-level Claude Desktop config
- d) Atmos writes `.mcp.json` at the project root, the file that Claude Desktop reads

> **Explanation:** Without a terminal, the scope falls back to `project`, and Claude Desktop, like Windsurf, Cline,
> Antigravity and Copilot CLI, supports only user-scope installs, so the project scope is rejected with a hint to use
> `--scope user`; `--global` is the alias that writes the app's own user-level config file. Atmos does not switch
> scopes on its own, nothing is written into the repository, and `.mcp.json` at the project root is read by Claude
> Code.

---

### Question 23
<!-- objective: 1.3 -->

`atmos.yaml` contains:

```yaml
ai:
  enabled: true
  default_provider: anthropic
  max_history_messages: 20
  tools:
    enabled: true
  instructions:
    enabled: true
    file: ATMOS.md
```

With a working provider, a long `atmos ai chat` conversation passes its 40th message. What happens to the content of `ATMOS.md`?

- **a) It is still sent with every request, because it is added after the history window is applied** <-
- b) It is no longer sent, because it fell out of the 20-message history window long ago
- c) It was sent only with the first request of the chat, so the model no longer receives it
- d) It is pruned before old messages, because it counts against the history limits first

> **Explanation:** The chat applies `max_history_messages` and `max_history_tokens` to the conversation first and
> then adds the project instructions as a leading system message. The instructions therefore never fall out of the
> window, are not pruned and are sent with every request, so there is no need to restate the conventions in a long
> chat.

---

### Question 24
<!-- objective: 1.4 -->

`atmos.yaml` sets `ai.enabled: true` and has no `sessions` block. A developer runs
`atmos ai ask --session release "What changed in prod?"` twice, expecting the second run to remember the first.
Why does the second run not see the first conversation?

- a) The first run saved the session, but `ask` reads stored history only together with `--context`
- b) The session is stored in memory only and was lost when the first process exited
- **c) Sessions are opt-in, so nothing is persisted until `ai.sessions.enabled: true` is set** <-
- d) A session name must be created first with `atmos ai sessions create release`

> **Explanation:** Session persistence is off unless `ai.sessions.enabled` is true, so the `--session` flag alone
> never stores a conversation and the second run cannot resume it. Setting `ai.sessions.enabled: true` makes `ask`
> save and reload the named session. `--context` adds stack context and has nothing to do with history, Atmos has no
> in-memory session store shared between processes, and there is no `sessions create` subcommand: a named session is
> created on first use.

---

### Question 25
<!-- objective: 1.3 -->

In `atmos ai chat`, the AI ignores the conventions written in the team's `ATMOS.md`, which sits at the repository
root (the Atmos base path). Which TWO settings can cause this? (Select TWO)

- **a) `ai.instructions.enabled` is not set** <-
- b) `ai.sessions.enabled` is false, so no project context is kept between requests
- **c) `ai.instructions.file` is set to `docs/ATMOS.md`, where no file exists** <-
- d) `ATMOS.md` is not committed to Git yet, so Atmos does not load the file
- e) `ai.context.enabled` is false, which also switches off the project instructions

> **Explanation:** Project instructions are loaded only when `ai.instructions.enabled` is true (default false), and a
> configured file that does not exist is skipped silently, with only a debug log. Instructions load independently of
> sessions and of context discovery, and Atmos reads the file from disk whether or not it is committed.

---

### Question 26
<!-- objective: 3.3 -->

The `ai` section sets only `enabled`, `default_provider: anthropic`, the provider entry and `tools.enabled: true`.
A user runs `atmos ai ask "What is the VPC CIDR in prod?"`. Before the AI calls any tool, what does the request to
the provider carry besides the instructions Atmos adds?

- a) The question plus the names of every stack and component, so the AI can pick tool arguments
- b) The question only; the tool definitions follow once the AI asks which tools are available
- **c) The question and the tool definitions, with their names, parameters and descriptions** <-
- d) The question plus a short-lived token that gives the provider read access to the repository

> **Explanation:** At first only metadata goes to the provider: the question and the tool definitions with their
> names, parameters and descriptions. No infrastructure data, not even a list of stack or component names, leaves
> the machine until the AI calls a tool; the tool runs locally and only its output is sent back. The tool
> definitions travel with the first request rather than on demand, and the provider never gets access to the
> repository.

---

### Question 27
<!-- objective: 6.1 -->

Which THREE statements about declarative skill sources are correct? (Select THREE)

- **a) `atmos ai skill add <source> --name <label>` only edits the configuration; `sync` installs** <-
- b) `atmos ai skill sync --check --dry-run` previews the changes and checks the installed state in one run
- **c) `atmos ai skill sync --check` writes nothing and exits nonzero for missing or stale copies** <-
- d) `atmos ai skill sync --frozen` refuses to install skill copies that are missing from the project
- **e) A plain `sync` keeps obsolete owned copies and reports them; `--prune` removes them** <-
- f) `skills.lock.yaml` is machine-local state, so it belongs in `.gitignore` next to installed copies

> **Explanation:** `add`, `set` and `remove` only edit declarations, and `atmos ai skill sync` installs or reconciles
> them. `sync --check` checks offline without writing and fails for missing, stale, modified or obsolete copies; a
> plain `sync` keeps and reports obsolete owned copies, while `--prune` removes the unchanged ones. `--check` cannot
> be combined with `--dry-run`, `--frozen` requires matching locks but may install missing copies, and
> `skills.lock.yaml` is meant to be committed.

---

### Question 28
<!-- objective: 6.1 fixture: q0068 -->

A new project's `atmos.yaml` has no `ai` section, and the laptop has no network connection. A developer runs
`atmos ai skill list`. What happens?

- **a) It lists the bundled catalog, marking each skill as installed or available** <-
- b) It fails, because skill commands need `ai.enabled: true` in `atmos.yaml`
- c) It fails, because the skill catalog is downloaded from GitHub on each run
- d) It prints an empty list, because only installed skills are listed by default

> **Explanation:** The official skill catalog is embedded in the binary, so `atmos ai skill list` works offline and
> shows the whole catalog plus installed skills, with a filled dot for installed and a hollow dot for available
> ones. It does not need an `ai` section. Showing only installed skills is what `--installed` does.

---

### Question 29
<!-- objective: 1.4 fixture: q0069 -->

A teammate sends `release-review.json`, exported from their session `release-review`. The developer already has a
session with that name in the project and runs `atmos ai sessions import release-review.json`. What happens, and how
can they keep both sessions?

- a) The imported messages are appended to the existing `release-review` session
- b) Atmos imports it as `release-review-1` automatically, so both sessions are kept
- **c) The import fails because the name exists; `--name <new-name>` keeps both** <-
- d) The import replaces the existing session; `--overwrite` would merge both histories

> **Explanation:** Without `--name`, the import uses the checkpoint's own session name, and a name that already exists
> makes the import fail. `--name` imports it under another name, and `--overwrite` deletes the existing session and
> replaces it with the imported one. Atmos never appends, merges or renames automatically.

---

### Question 30
<!-- objective: 5.2 fixture: q0070 -->

Before writing a subagent definition, an engineer needs the names of the tools that the external `aws-docs` MCP
server offers. Which command prints them?

- a) `atmos mcp status`, which shows each server's tool names in its TOOLS column
- b) `atmos mcp test aws-docs`, which prints every tool name after the handshake
- **c) `atmos mcp tools aws-docs`** <-
- d) `atmos mcp list`, which reads the tool names from `mcp.servers` without starting servers

> **Explanation:** `atmos mcp tools <name>` starts the server, completes the MCP handshake, prints one row per tool
> with its description and shuts the server down. `atmos mcp status` shows only a tool count per server,
> `atmos mcp test` reports only how many tools are available, and `atmos mcp list` starts nothing and shows no tool
> information.

---

### Question 31
<!-- objective: 5.2 fixture: q0071 -->

A new project's `atmos.yaml` has no `mcp` section at all. A developer runs `atmos mcp list` to see what is
available. What does the command print?

- a) An empty table with the NAME, STATUS and DESCRIPTION headers, and exit code 0
- b) An error that `mcp.servers` must declare at least one server, and exit code 1
- c) A row for `atmos`, Atmos's own server, which is always listed with STATUS `stopped`
- **d) A note that no servers are configured, plus hints to enable MCP and add `self`** <-

> **Explanation:** With no `mcp.servers`, `atmos mcp list` prints an informational note that no MCP servers are
> configured and exits successfully. Because `mcp.enabled` is off, the hint is to run
> `atmos config set mcp.enabled true` and then `atmos mcp add self`. Atmos's own server is never listed until it is
> added under `mcp.servers`, and an empty configuration is not an error.

---

### Question 32
<!-- objective: 4.3 -->

A team uses Cursor and Windsurf and wants the Atmos agent skills inside their infrastructure repository, refreshed by
one command when the skills change. What do the docs recommend?

- a) Install them from the Cursor marketplace with `/plugin install atmos@cloudposse`
- **b) Vendor the `agent-skills` folder of the Atmos repository with `atmos vendor pull`** <-
- c) Clone the Atmos repository next to the project and point both tools at its skills
- d) Run `atmos mcp install --client cursor`, which installs the skills with the server

> **Explanation:** Cursor, Windsurf, GitHub Copilot, Gemini CLI and Codex have no third-party marketplace for Atmos
> skills, so the docs add a `vendor.yaml` source for `agent-skills` in the Atmos repository and run
> `atmos vendor pull --component agent-skills`, which also updates them later. Users do not need to clone the Atmos
> repository, the plugin marketplace is the Claude Code path, and `atmos mcp install` writes only MCP server entries.

---

### Question 33
<!-- objective: 5.3 fixture: q0073 -->

The project uses the `anthropic` provider with `ai.tools.enabled: true`. `mcp.servers` defines `aws-docs`,
`aws-iam` and `github`, and routing is enabled. A user runs
`atmos ai ask --mcp aws-iam,aws-billing "List the admin roles"`. Which servers start?

- **a) Only `aws-iam`; Atmos warns that `aws-billing` is not configured, and routing is skipped** <-
- b) `aws-iam` plus the servers that routing selects for the question; `aws-billing` is dropped
- c) None, because the command fails when a name given to `--mcp` is not under `mcp.servers`
- d) All three configured servers, because `--mcp` takes effect only in `atmos ai chat`

> **Explanation:** `--mcp` on `atmos ai ask`, `chat` and `exec` names the servers to start and skips automatic routing.
> A name that is not under `mcp.servers` only produces a warning listing the available names, and the valid names
> still start. The flag replaces routing rather than adding to it, and an unknown name does not abort the command.

---

### Question 34
<!-- objective: 3.3 -->

In `atmos ai chat` with `ai.tools.enabled: true`, a user asks which secrets the `prod` stack declares and whether
they are set. The AI calls `atmos_secret_list`. What does the tool return?

- a) The secret values, masked with the Gitleaks patterns before they are sent on
- b) The status of each secret after logging in to each store, like `secret list --verify`
- c) Nothing until the user approves a prompt, because the tool reads secret values
- **d) The declared secrets and their status, with no values and no authentication** <-

> **Explanation:** `atmos_secret_list` returns metadata only: the declared secrets and whether they are initialized.
> It never authenticates, never contacts a remote secret backend and never decrypts, so local SOPS secrets show a real
> status and remote-store secrets show unknown. It is read-only, so it runs without a confirmation prompt, and no
> value, masked or not, is returned.

---

### Question 35
<!-- objective: 4.4 fixture: q0075 -->

After narrowing `ai.tools.allowed`, a developer wants to see exactly which tools the Atmos MCP server registers.
What should they do?

- a) Nothing more, because the server reloads `atmos.yaml` and its tool list on every call
- **b) Restart it with `ATMOS_LOGS_LEVEL=Debug` and read the "Registering MCP tool" lines on stderr** <-
- c) Start it with `--logs-level=Debug` and read the debug log file that it writes under `.atmos/`
- d) Run `atmos describe config --query .ai.tools.allowed`, which lists the tools it registered

> **Explanation:** With debug logging (`ATMOS_LOGS_LEVEL=Debug` or `--logs-level=Debug`), `atmos mcp start` logs a
> "Registering MCP tool" line for each tool and the total count. Logs go to stderr by default, not to a file under
> `.atmos/`. The server reads `atmos.yaml` once at startup, so a restart is needed after a change, and
> `describe config` shows the configured patterns, not what was registered.

---

### Question 36
<!-- objective: 5.3 fixture: q0076 -->

A team shares its servers by running `atmos mcp export -o tools/mcp/team-servers.json` in a fresh clone, where the
`tools/mcp/` folder does not exist yet. What does the command produce?

- **a) A new `tools/mcp/` folder with a JSON `mcpServers` file only its owner can read** <-
- b) An error, because `atmos mcp export` writes only into folders that already exist
- c) `.mcp.json` in the current directory, since `-o` names only the parent folder
- d) The JSON file, made readable by everyone so that teammates and CI jobs can load it

> **Explanation:** Export creates missing parent directories and writes the output file with owner-only permissions,
> not world-readable ones. An output path that does not end in `.toml` produces JSON with an `mcpServers` object.
> `-o` names the output file itself, and `.mcp.json` is only its default.

---

### Question 37
<!-- objective: 2.5 -->

A script written in the Atmos automation language calls `atmos.mcp("start")` and on the next line
`atmos.mcp("tools", "aws-docs")`. What happens?

- a) The server starts in the background and the call returns, so the tools call runs at once
- **b) The script waits at the start call until the server exits, and only then lists the tools** <-
- c) Both calls run in parallel, because each `atmos.mcp` call starts its own process
- d) The start call fails, because `start` is not a subcommand that `atmos.mcp` accepts

> **Explanation:** `atmos.mcp("start")` runs the Atmos MCP server until it is stopped, so the script blocks at that
> call. The inspection subcommands `list`, `status`, `tools` and `test` finish on their own and suit scripts. Calls
> run one after another, and `start` is one of the documented `atmos.mcp` subcommands.

---

### Question 38
<!-- objective: 6.2 -->

Which TWO capabilities does the Atmos language server provide today? (Select TWO)

- **a) Hover documentation for Atmos keywords such as `vars` and `settings`** <-
- b) Code actions that offer quick fixes for a reported diagnostic in a stack file
- **c) Diagnostics for YAML syntax errors in open `.yaml` files** <-
- d) Rename Symbol that renames a component across all of the stack files
- e) Find References that lists every stack where a component is used

> **Explanation:** The Atmos LSP server shows hover documentation for Atmos keywords such as `import`, `components`,
> `vars`, `settings` and `metadata`, and it reports YAML syntax errors as diagnostics in open YAML files. Code
> actions, Rename Symbol and Find References are listed as not yet implemented.

---

### Question 39
<!-- objective: 3.1 -->

`atmos ai chat` runs with an API provider, `ai.tools.enabled: true`, `ai.tools.mode` unset (so
`require_confirmation`), no `ai.tools.allowed` list and `ai.web_search.enabled: true`. Which THREE tools ask for confirmation before each call? (Select THREE)

- **a) `atmos_config_set`** <-
- b) `atmos_validate_schema`
- **c) `atmos_toolchain_add`** <-
- d) `atmos_auth_whoami`
- **e) `web_search`** <-
- f) `atmos_list_values`

> **Explanation:** In require-confirmation mode, tools that write files or reach outside the machine prompt before
> each call: `atmos_config_set` writes `atmos.yaml`, `atmos_toolchain_add` writes `.tool-versions` and `web_search`
> makes an external request. `atmos_validate_schema`, `atmos_auth_whoami` and `atmos_list_values` are read-only and
> run without a prompt.

---

### Question 40
<!-- objective: 2.3 fixture: q0080 -->

Which TWO ways pass the prompt to `atmos ai exec`? (Select TWO)

- **a) One quoted argument, as in `atmos ai exec "List all stacks"`** <-
- b) Several unquoted words, as in `atmos ai exec List all stacks`
- **c) Standard input with no argument, as in `atmos ai exec < prompt.txt`** <-
- d) A `--prompt` flag, as in `atmos ai exec --prompt "List all stacks"`
- e) The `ATMOS_AI_PROMPT` environment variable, read when no argument is given

> **Explanation:** `atmos ai exec` takes the prompt as a single positional argument, or from standard input (a pipe,
> a here-doc or a redirected file) when no argument is given. Unquoted words are several arguments, which exec
> rejects because it accepts at most one. There is no `--prompt` flag and no `ATMOS_AI_PROMPT` variable, and with
> neither an argument nor stdin data exec fails with "prompt is required".

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | c | 2 | d | 3 | d |
| 4 | b | 5 | b | 6 | b |
| 7 | d | 8 | c | 9 | a |
| 10 | a | 11 | b | 12 | c |
| 13 | c | 14 | d | 15 | a |
| 16 | a | 17 | a,c | 18 | b |
| 19 | d | 20 | a | 21 | d |
| 22 | b | 23 | a | 24 | c |
| 25 | a,c | 26 | c | 27 | a,c,e |
| 28 | a | 29 | c | 30 | c |
| 31 | d | 32 | b | 33 | a |
| 34 | d | 35 | b | 36 | a |
| 37 | b | 38 | a,c | 39 | a,c,e |
| 40 | a,c | | | | |

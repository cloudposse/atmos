# Atmos Certified Specialist - AI & MCP (ACS-AI-001) - Practice Exam 4 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 4.1 -->

A platform team runs `atmos mcp start --transport http --port 8080` on a shared jump host. They need the URL to
register in their AI clients and a URL for the load balancer's liveness probe. Which pair is correct?

- **a) MCP endpoint `http://localhost:8080/`, liveness probe `GET http://localhost:8080/health`** <-
- b) MCP endpoint `http://localhost:8080/mcp`, liveness probe `GET http://localhost:8080/health`
- c) MCP endpoint `http://localhost:8080/health`, liveness probe `GET http://localhost:8080/health`
- d) MCP endpoint `http://localhost:8080/mcp`, liveness probe `GET http://localhost:8080/status`

> **Explanation:** With the http transport the whole Streamable HTTP protocol (POST, GET and DELETE) is served on the
> root path `/`, and `GET /health` returns a small healthy status for monitoring. There is no `/mcp` path, the health
> path is only a liveness probe and not the MCP endpoint, and no `/status` path is registered.

---

### Question 2
<!-- objective: 1.1 -->

A team sets these history limits for `atmos ai chat`:

```yaml
ai:
  enabled: true
  default_provider: anthropic
  max_history_messages: 10
  max_history_tokens: 50000
```

A conversation now holds 80 messages, and the latest 10 messages add up to about 3,000 tokens. Which part of the
earlier history does Atmos send with the next request?

- a) As many recent messages as fit in 50,000 tokens, because the token limit overrides the message count
- b) All 80 messages, because the history limits apply only to sessions saved with `--session`
- **c) The latest 10 messages, because Atmos applies whichever limit prunes more** <-
- d) The latest 10 messages, and the older 70 messages are deleted from the stored session

> **Explanation:** When both limits are set, Atmos computes a cut-off for each and keeps the more restrictive window,
> here the 10-message limit. The token limit does not override the message count, the limits apply to every chat
> conversation whether or not it is saved, and pruning only trims what is sent - stored messages are not deleted.

---

### Question 3
<!-- objective: 4.2 -->

Claude Code is connected to the Atmos MCP server. A developer asks which components and stacks their feature branch
changes. The repository's base branch is `develop`, not `main`. Which tool call gives the right answer?

- **a) `describe_affected` with `ref` set to `origin/develop`** <-
- b) `describe_affected` with no arguments, because it compares against `HEAD~1`
- c) `atmos_describe_dependents` for the component that was edited
- d) `describe_affected` with `component` and `stack` set for the edited component

> **Explanation:** The `describe_affected` tool compares the current branch with a Git reference and lists the
> affected component and stack pairs; its only parameters are an optional `ref` and `verbose`, and `ref` defaults to
> `main`, so this repository must pass its own base. It does not default to the previous commit and takes no
> component or stack, and the dependents tool answers which components depend on a given one, not what a branch changed.

---

### Question 4
<!-- objective: 5.1 -->

A project splits its configuration into a root `atmos.yaml` (with no `mcp` section), `.atmos.d/ai.yaml` (only the
`ai` section) and `.atmos.d/mcp.yaml`, which declares `mcp.servers` with one server. No profile is active. An
engineer runs `atmos mcp add https://tickets.example.com/mcp --name tickets`. Which file receives the new entry?

- a) The root `atmos.yaml`, because `add` always writes new servers to the root configuration file
- **b) `.atmos.d/mcp.yaml`, because it is the highest-precedence file that already declares `mcp.servers`** <-
- c) A new `.atmos.d/tickets.yaml` fragment, because `add` creates one new fragment file for each server
- d) None until `--config .atmos.d/mcp.yaml` is passed, because `add` refuses to choose a fragment

> **Explanation:** Without `--config`, a new server goes to the highest-precedence file that already declares
> `mcp.servers`, so a modular configuration is not split; the root `atmos.yaml` is used only when nothing declares
> it. The command never creates new fragment files, and `--config` is an explicit override rather than a requirement.

---

### Question 5
<!-- objective: 6.1 -->

The repository root holds `.claude/` and an `atmos.yaml` with `base_path: ./infra`. From the repository root, an
engineer runs:

```bash
atmos ai skill install atmos-terraform --path tools/skills --client claude-code
```

What happens?

- a) The skill lands in `tools/skills` and in `.claude/skills/`, because `--client` adds a second target
- **b) The skill lands under `tools/skills`, Atmos warns that `--client` is ignored, and Claude Code gets no copy** <-
- c) The command is rejected, because `--path` and `--client` are mutually exclusive flags
- d) The skill lands under `infra/tools/skills`, because relative paths resolve against `base_path`

> **Explanation:** An explicit `--path` takes manual control of the install location and skips distribution to AI
> clients, so `--client`, `--scope`, `--global` and `--all-clients` are ignored with a warning. The flags are not
> rejected as a conflict, no copy goes into `.claude/skills/`, and a relative `--path` resolves against the current
> working directory, not against `base_path`.

---

### Question 6
<!-- objective: 5.1 -->

A project declares these external servers and runs `atmos mcp export` to share them with teammates:

```yaml
mcp:
  servers:
    aws-cost:
      command: uvx
      args: ["awslabs.cost-explorer-mcp-server@latest"]
      description: "AWS cost data"
      identity: finance-readonly
      optional: true
    wiki:
      type: http
      url: https://wiki.example.com/mcp
```

Which THREE keys never appear as keys in the server entries that `atmos mcp export` writes? (Select THREE)

- **a) `description` of the `aws-cost` server** <-
- b) `command` of the `aws-cost` server
- **c) `identity`** <-
- d) `args`
- **e) `optional` of the `aws-cost` server** <-
- f) `url` of the `wiki` server

> **Explanation:** An exported entry has only `type`, `url`, `command`, `args`, `env`, `headers` and `cwd`, so the
> Atmos extensions `description` and `optional` are left out, and `identity` is turned into a wrapper: the entry runs
> `atmos auth exec` with the identity as an argument and the original command after `--`. That wrapper still has
> `command` and `args` keys, and an http server keeps its `url`.

---

### Question 7
<!-- objective: 2.4 -->

An engineer runs this command:

```bash
atmos terraform plan rds -s prod --ai -- -var="maintenance_window=sun:03:00-sun:04:00"
```

Which TWO items are part of the prompt that the `--ai` analysis sends to the AI provider? (Select TWO)

- **a) The output that the plan wrote to stdout** <-
- **b) The stderr output, including the formatted error when the plan failed** <-
- c) The `-var` argument given after `--`, as part of the command label
- d) The merged stack configuration of `rds` in the `prod` stack
- e) Results of Atmos tools that the AI calls to read more of the project

> **Explanation:** The `--ai` flag tees stdout and stderr while the command runs and then sends both captured
> streams, with the error appended when the command failed, in one request. The command label stops at `--`, so
> native tool arguments such as `-var` values are left out. The analysis sends no stack configuration and makes a
> plain request with no tools, so there are no tool results.

---

### Question 8
<!-- objective: 4.2 fixture: q0128 -->

A team wants `atmos mcp start` to expose only the listing and describe tools, and writes:

```yaml
ai:
  enabled: true
  tools:
    enabled: true
mcp:
  enabled: true
  tools:
    allowed:
      - "atmos_list_stacks"
      - "atmos_describe_*"
```

What is the effect of the `mcp.tools.allowed` list?

- **a) None: `mcp.tools` is not a setting and is dropped at load, so every Atmos tool stays exposed** <-
- b) Only the matching tools are exposed over MCP, while `atmos ai chat` keeps its full tool set
- c) `atmos validate schema` rejects `mcp.tools` as an unknown key, so the server will not start
- d) Atmos moves the list to `ai.tools.allowed` at load time and prints a warning about the move

> **Explanation:** There is no `mcp.tools` field, so the list is silently dropped: `describe config` shows `mcp`
> without it and `ai.tools` without an `allowed` list, and `validate schema` passes. The set of tools that
> `atmos mcp start` registers is narrowed only by the shared `ai.tools.allowed` list, so there is no MCP-only list,
> the key is not rejected, and Atmos does not move it. The intended filter belongs in `ai.tools.allowed`.

---

### Question 9
<!-- objective: 1.4 fixture: q0129 -->

Sessions are enabled in a project. Which THREE statements about `atmos ai sessions clean` are true? (Select THREE)

- **a) Without `--older-than`, it deletes sessions older than 30 days** <-
- **b) `--older-than 0d` deletes every saved session now** <-
- c) `--older-than -1d` also deletes every saved session now
- **d) A session created six months ago and resumed yesterday survives `--older-than 30d`** <-
- e) `--older-than 3m` deletes the sessions older than three minutes
- f) `--older-than 1y` deletes the sessions older than one year

> **Explanation:** The default retention is 30 days, `0d` sets the cut-off to now, and age is measured from a
> session's last update, which every new message refreshes. Negative durations are rejected with an error, the `m`
> unit means months of 30 days, and only the `h`, `d`, `w` and `m` units are supported, so `1y` is an error.

---

### Question 10
<!-- objective: 2.1 -->

A project has this configuration and no other `ai` keys:

```yaml
ai:
  enabled: true
  default_provider: anthropic
  providers:
    anthropic:
      model: claude-sonnet-4-6
      api_key: !env CI_ANTHROPIC_KEY
```

A user runs `atmos ai ask "Which stacks deploy the vpc component?"`. What happens with Atmos tools?

- a) Atmos calls `atmos_list_stacks` and `atmos_describe_component` and answers from their results
- **b) The AI answers without calling any Atmos tool, because `ai.tools.enabled` defaults to `false`** <-
- c) Atmos uses its tools for this run only when the user adds the `--tools` flag to the command
- d) Atmos asks for approval before each tool call, because `mode` defaults to `require_confirmation`

> **Explanation:** Atmos tools are off until `ai.tools.enabled: true` is set, so with an API provider `ask` answers
> without looking anything up through tools. There is no `--tools` flag (the opposite flag, `--no-tools`, turns
> tools off for one run when they are enabled), and the confirmation mode only matters once tools are enabled.

---

### Question 11
<!-- objective: 2.2 -->

On a fresh machine, `ai.enabled` is `true` and a provider is configured, but no skill is installed, there are no
inline `ai.skills` entries and `ai.default_skill` is not set. What happens when the user runs `atmos ai chat`?

- a) Chat refuses to start and tells the user to run `atmos ai skill install` before it can begin
- b) Chat installs the bundled Atmos skills into the project, then starts the session
- **c) Chat starts with a built-in fallback skill; installing skills stays optional** <-
- d) Chat fails because `ai.default_skill` must name a skill before a session starts

> **Explanation:** When the skill registry is empty, chat registers a built-in fallback skill and starts
> normally. It never installs skills by itself (it only loads installed skills and inline
> entries), and without `ai.default_skill` it uses the first available skill or the fallback.

---

### Question 12
<!-- objective: 3.1 -->

In `atmos ai chat`, an engineer asks: "Are any of our vendored components behind their upstream releases? Do not
change anything." Which Atmos tool fits this request?

- a) `atmos_vendor_update`, which only previews new versions until the user approves them
- b) `atmos_vendor_diff`, which lists every component that has a newer upstream tag
- **c) `atmos_vendor_check_updates`, which reports newer versions and writes nothing** <-
- d) `atmos_vendor_config_list`, which lists the upstream versions available per source

> **Explanation:** The check-updates tool is read-only and reports whether Git-sourced vendored components have a
> newer version than the pinned one. The update tool writes the new pins, the diff tool shows a unified diff between
> the pinned version and another ref, and the config-list tool lists raw setting paths from the vendor manifest.

---

### Question 13
<!-- objective: 2.3 -->

A CI step runs the following on a new runner where the shared configuration was not deployed, so `ai.enabled` is
`false`:

```bash
atmos ai exec --format json "Summarize the drift in prod" > result.json
```

What does the command do?

- a) Writes a JSON document with `"success": false` and an `error.type` to stdout, and exits 0
- b) Writes a JSON document with `"success": false` to stdout, and exits with a nonzero code
- **c) Writes nothing to stdout, prints the error on stderr, and exits with code 1** <-
- d) Falls back to text and writes `Error: <message>` to stdout, then exits with code 1

> **Explanation:** Failures before the prompt runs, such as AI being disabled, an invalid format, a missing prompt or
> an AI client that cannot be created, return before any formatter runs, so stdout stays empty and the command exits
> with code 1. A JSON document with `success: false` is written only when the run reached execution, and the text
> format is not used as a fallback, so scripts must check the exit status before parsing stdout.

---

### Question 14
<!-- objective: 5.2 fixture: q0134 -->

A project's `atmos.yaml` declares two external servers, `cloud-docs` (a `uvx` command) and `tickets` (an http URL),
and has no `mcp.enabled` key. A teammate says the external servers will not work until `mcp.enabled: true` is set.
Which statement is correct?

- a) True: `mcp.enabled` gates every MCP feature, so `atmos mcp list` fails until it is set
- b) True: Atmos connects to external servers only when both `ai.enabled` and `mcp.enabled` are set to true
- c) False: `ai.enabled: true` turns on both the external servers and the Atmos MCP server
- **d) False: `mcp.enabled` gates only Atmos running as a server, and `atmos mcp list` shows both** <-

> **Explanation:** The `mcp.enabled` setting (default `false`) controls only Atmos acting as an MCP server, such as
> `atmos mcp start` and the `self` preset; the client side that uses `mcp.servers` does not check it, and
> `atmos mcp list` shows both servers with the status `stopped`. Enabling AI does not enable the MCP server either.

---

### Question 15
<!-- objective: 2.3 -->

A nightly job runs `atmos ai exec --format markdown "Review last night's plans" --output report.md`, and the run
succeeds. What does `report.md` contain?

- a) The response followed by the token counts for the request, the response and the cached prompt
- **b) The response, plus a `## Tool Executions` list with each tool's status and time only when tools ran** <-
- c) The response and a `## Tool Executions` section that is always written, even when no tool was called
- d) The same text as `--format text`, which also lists every tool call after the response text

> **Explanation:** The markdown format prints the response and, only when tools were called, a separator and a
> "Tool Executions (N)" list with each tool's status mark, name and duration (plus the error of a failed call). The
> section is left out when there were no tool calls, token usage appears only in the JSON format, and the text format
> prints just the response.

---

### Question 16
<!-- objective: 5.2 fixture: q0136 -->

A company routes Atmos Pro through a gateway and configures:

```yaml
settings:
  pro:
    workspace_id: ws-platform-42
mcp:
  servers:
    atmos-pro:
      type: http
      url: https://pro-gateway.example.com/mcp
      description: "Atmos Pro through the company gateway"
```

What does `atmos mcp list` print?

- a) Only the `atmos-pro` row, because a server keyed `atmos-pro` is already configured
- b) The `atmos-pro` row, after Atmos adds the hosted Atmos Pro server as a second entry
- c) The `atmos-pro` row and a reminder to set `mcp.enabled: true` to use Atmos Pro tools
- **d) The `atmos-pro` row and a reminder to run `atmos mcp add atmos-pro`** <-

> **Explanation:** When `settings.pro.workspace_id` is set, the list and status commands look for a server whose URL
> is the hosted Atmos Pro endpoint, not for a key name, so this gateway entry still gets the reminder to run
> `atmos mcp add atmos-pro`. Atmos only suggests the command and never adds a server itself, and the reminder is
> driven by the workspace id, not by `mcp.enabled`.

---

### Question 17
<!-- objective: 1.1 -->

A project uses this provider entry, and users report that long `atmos ai chat` answers are cut off:

```yaml
ai:
  default_provider: openai
  providers:
    openai:
      model: o3
      max_tokens: 2000
```

Which statement about `max_tokens` is correct?

- a) It limits the conversation history sent per request, so raising it keeps more context
- b) It is ignored for o3, which needs a separate `max_completion_tokens` key in atmos.yaml
- c) It limits how many tool calls one request can make, so long answers stop early
- **d) It caps each response, and Atmos sends it to o3 as `max_completion_tokens` for you** <-

> **Explanation:** The provider's `max_tokens` is the maximum length of each AI response, and for models that need
> `max_completion_tokens`, such as the o-series and gpt-5, Atmos sends the same value under that name. There is no
> `max_completion_tokens` key in atmos.yaml, history is limited by `ai.max_history_tokens` and
> `ai.max_history_messages`, and tool calls per request are limited by `ai.max_tool_iterations`.

---

### Question 18
<!-- objective: 2.4 -->

AI is enabled with a working provider. Only the `atmos-terraform` skill is installed and there are no inline
`ai.skills` entries. An engineer runs:

```bash
atmos terraform plan vpc -s dev --ai --skill atmos-terraform,atmos-helm
```

What happens?

- **a) The command fails before the plan runs and reports `atmos-helm` as a skill that is not found** <-
- b) The plan runs and the analysis uses `atmos-terraform`, skipping the missing `atmos-helm`
- c) Atmos installs `atmos-helm` from the bundled catalog, then runs the plan with both skills
- d) The plan runs first, and then the analysis step fails because `atmos-helm` is missing

> **Explanation:** Every `--skill` name must resolve to an installed skill, a project skill or an inline entry, and
> Atmos validates the list during setup, before output capture and the command start, failing with "AI skill not
> found" and the missing names. Unknown names are not skipped, missing skills are never downloaded automatically
> (the error only gives a hint), and the plan never runs.

---

### Question 19
<!-- objective: 3.2 -->

A team configures tool permissions as follows and works in an interactive `atmos ai chat` session with the
`anthropic` provider:

```yaml
ai:
  tools:
    enabled: true
    mode: require_confirmation
    allowed:
      - "atmos_stack_config_*"
    restricted:
      - atmos_stack_config_set
```

The AI calls `atmos_stack_config_set`. What happens?

- a) Atmos prompts for confirmation, because `restricted` always wins over `allowed`
- **b) The tool runs without a prompt, because `allowed` is checked before `restricted`** <-
- c) Chat fails at startup, because a tool cannot be listed as both allowed and restricted
- d) The call is denied, because a restricted tool cannot be approved inside chat

> **Explanation:** For chat, ask and exec, the permission flow checks the yolo mode, then `blocked`, then the allow
> mode, then the `allowed` list, and only then `restricted`, so a tool in both lists is auto-approved. The overlap is
> not a configuration error, and denial is what `blocked` does, not `restricted`.

---

### Question 20
<!-- objective: 2.5 -->

A Starlark automation script runs:

```python
result = atmos.ai("exec", "List the stacks that deploy eks")
report = json.decode(result.stdout)
```

The `json.decode` call fails. What is the cause and the fix?

- a) The default stream mode leaves `result.stdout` empty; pass `output = "capture"` to fill it
- b) `atmos.ai` already returns parsed JSON, so the script must read `result.data` instead
- c) Capture mode is missing; with `output = "capture"`, exec switches to JSON by itself
- **d) `atmos.ai` keeps the CLI's text format; pass `flags = {"format": "json"}` to get JSON** <-

> **Explanation:** Only the query wrappers (`atmos.list`, `atmos.describe`, `atmos.config("get", ...)` and the stack
> getters) switch to captured output and add `--format json`, so `atmos.ai` runs exec with its default text format.
> The default stream mode shows the output live and also captures it, so `stdout` is not empty, and capture mode
> alone does not change the format.

---

### Question 21
<!-- objective: 4.3 -->

A project has `ai.enabled: true`, `mcp.enabled: true`, and one entry under `mcp.servers`, named `aws-docs`. An
engineer runs `atmos mcp install --client claude-code`, expecting Claude Code to get Atmos's own tools. What does
the command write?

- a) Both `aws-docs` and an `atmos` entry, because `mcp.enabled: true` adds Atmos's own server
- b) Nothing, because `mcp.enabled: true` requires an `atmos` entry before any install can run
- c) Only an `atmos` entry, because `mcp.enabled: true` replaces the external server list
- **d) Only `aws-docs`; Atmos's own server is installed only when it is listed in `mcp.servers`** <-

> **Explanation:** `atmos mcp install` installs exactly the servers declared under `mcp.servers` (or the names given
> as arguments), so Atmos's own server must be listed there, for example with `atmos mcp add self`, which adds an
> entry that runs `atmos mcp start`. The `mcp.enabled` flag does not add, require or replace any entry.

---

### Question 22
<!-- objective: 4.3 -->

`mcp.servers` declares two servers. In CI, a repository that has none of the client config files or client folders
that install looks for (such as `.claude/`, `.cursor/`, `.vscode/` or `.goose/`) runs `atmos mcp install --yes`.
What happens?

- **a) No client file is written, and Atmos warns that no AI clients were detected** <-
- b) Atmos installs into all supported clients, because none was detected in the project
- c) Atmos installs into every client whose executable it finds on the `PATH`
- d) The `--yes` flag selects every supported client, so all client files are written

> **Explanation:** Without `--client` or `--all-clients`, install targets only the clients it detects from config
> files or signal folders, and a non-interactive run that detects none writes nothing and warns, suggesting an
> explicit `--client`. It never falls back to all clients, detection does not look at executables, and `--yes` only
> skips prompts.

---

### Question 23
<!-- objective: 6.2 -->

In an editor connected to `atmos lsp start`, a developer is typing in the open stack file `stacks/dev.yaml`, and the
list on the last line is not closed yet:

```yaml
import: catalog/vpc
components:
  terraform:
    vpc:
      vars:
        availability_zones: [us-east-1a, us-east-1b
```

Which diagnostics does the language server publish for this file?

- a) A YAML syntax error and an error that `import` should be an array
- b) Only an error that `import` should be an array, since syntax is left to the editor
- **c) Only the YAML syntax error; the structure checks run after the file parses** <-
- d) A warning for the unclosed list, since syntax problems never block a save

> **Explanation:** The server first parses the open document, and when the YAML does not parse it publishes only the
> syntax error, with error severity. The Atmos structure checks, such as `import` having to be an array, run only on a
> document that parses, so the string `import` is reported once the list is closed. The server checks syntax itself
> as the document changes, and syntax problems are errors, not warnings.

---

### Question 24
<!-- objective: 3.2 fixture: q0144 -->

After an upgrade, a project still has this older tool configuration:

```yaml
ai:
  enabled: true
  tools:
    enabled: true
    blocked_tools:
      - execute_bash_command
      - "write_*"
```

What is the state of the block list?

- a) It still applies, because `blocked_tools` is kept as a deprecated alias of the newer `blocked` key
- b) Atmos stops loading with an error that says `blocked_tools` was renamed to `blocked`
- c) Atmos moves the entries to `blocked` when loading and prints a deprecation warning
- **d) It is silently dropped: `describe config` shows no block list and `validate schema` passes** <-

> **Explanation:** The list keys were renamed to `allowed`, `restricted` and `blocked`, and the old `*_tools` names
> are no longer read. The configuration loads without an error or warning, `describe config` shows `ai.tools`
> without any block list and `validate schema` passes, so the configuration has no block list until the key is
> renamed.

---

### Question 25
<!-- objective: 5.3 -->

A server uses an Atmos Auth identity:

```yaml
mcp:
  servers:
    aws-security:
      command: uvx
      args: ["awslabs.well-architected-security-mcp-server@latest"]
      identity: security-readonly
```

With a valid Atmos Auth session for that identity, an engineer wants to check that the server starts and answers
with its credentials before installing it into AI clients. Which approach is right?

- **a) Run `atmos mcp test aws-security`; it injects the identity's credentials as `atmos ai` does** <-
- b) Wrap it as `atmos auth exec -i security-readonly -- atmos mcp test aws-security`
- c) Remove `identity` while testing, because `mcp test` supports only servers without credentials
- d) Run `atmos mcp list`, which starts the server with its identity and reports the result

> **Explanation:** The management commands that start servers (`test`, `tools`, `status` and `restart`) use the same
> start options as Atmos AI: the command is resolved through the toolchain and servers with an `identity` get Atmos
> Auth credentials injected. Wrapping the command yourself is unnecessary, `mcp test` is documented for credentialed
> servers, and `mcp list` reads the configuration without starting anything.

---

### Question 26
<!-- objective: 1.2 -->

An Azure OpenAI resource named `contoso-ai` has a deployment named `prod-chat` that runs `gpt-4o`. Other provider
keys, such as the API key, are left out. Which configuration sets the provider name, `model` and `base_url`
correctly?

- a)
```yaml
ai:
  default_provider: azure
  providers:
    azure:
      model: prod-chat
      base_url: https://contoso-ai.openai.azure.com
```
- **b)** <-
```yaml
ai:
  default_provider: azureopenai
  providers:
    azureopenai:
      model: prod-chat
      base_url: https://contoso-ai.openai.azure.com
```
- c)
```yaml
ai:
  default_provider: azureopenai
  providers:
    azureopenai:
      model: gpt-4o
      base_url: https://contoso-ai.openai.azure.com
```
- d)
```yaml
ai:
  default_provider: azureopenai
  providers:
    azureopenai:
      model: prod-chat
```

> **Explanation:** The provider key is `azureopenai`, `model` must be the deployment name from the Azure portal, and
> `base_url` must point at the resource endpoint. The key `azure` is not a provider name, the OpenAI model name is
> not what Azure routes on, and `base_url` has no default for Azure, so Atmos refuses to create the client without it.

---

### Question 27
<!-- objective: 1.3 -->

A project enables AI with the `anthropic` provider, `ai.tools.enabled: true` and project instructions
(`ai.instructions.enabled: true` and `file: ATMOS.md`). The file starts with a plain paragraph, followed by
`## Runbooks` and `## Naming` sections. In `atmos ai chat`, what does Atmos send from this file?

- a) Only sections under the documented headings, such as `## Project Context`; others are skipped
- **b) The whole file as written, under a "Project Instructions (ATMOS.md)" heading** <-
- c) Nothing, because an unknown heading makes parsing fail and the instructions are skipped
- d) A summary that Atmos builds from each `##` section, so the raw file text is never sent

> **Explanation:** Atmos sends the full file content as-is under a project instructions heading, so any Markdown
> works and the documented section names are only suggestions. Headings are parsed for metadata only, unknown
> headings are fine and never make loading fail, and Atmos does not summarize the file.

---

### Question 28
<!-- objective: 6.2 -->

A team runs a browser-based editor on a remote development box and wants the Atmos language server available in
it while people work from their laptops. Which setup follows the documented security guidance?

- a) `--transport websocket --address 0.0.0.0:7777`, since browser sandboxing protects websocket traffic
- b) `--transport tcp --address 0.0.0.0:7777`, so every teammate connects to one shared server
- c) `--transport tcp` with the TLS certificate flags, so the server can be reached over the internet
- **d) `--transport websocket --address localhost:7777` on the box, reached through an SSH tunnel** <-

> **Explanation:** The default stdio transport has no network exposure; for tcp and websocket the docs say to bind
> to `localhost` only, use SSH tunneling for remote access and never expose the server directly to the internet,
> because it has no authentication. Binding to `0.0.0.0` exposes it, and the command has only `--transport` and
> `--address` flags, with no TLS options.

---

### Question 29
<!-- objective: 3.3 -->

Sessions are enabled. Last week, in the session `prod-review`, an engineer pasted AWS account IDs and an internal
hostname. Today they run `atmos ai ask --session prod-review "What should we check next?"` with the same provider.
What reaches the AI provider?

- **a) The new question together with the stored history, including last week's account IDs** <-
- b) Only the new question, because the provider still holds the earlier turns of the session
- c) Only the new question, because stored sessions are synced to the provider in the background
- d) The new question and the session name, which the provider uses to look up the earlier turns

> **Explanation:** Sessions are stored in a local database and sent nowhere while stored, but resuming one loads the
> stored messages and sends them with the new request, so earlier sensitive details reach the provider again. The
> provider keeps no conversation state for Atmos, nothing is synced in the background, and the session name is
> never used as a provider-side lookup.

---

### Question 30
<!-- objective: 2.5 -->

A Starlark script runs:

```python
result = atmos.ai("exec", "Summarize drift", flags = {"f": "json", "format": "text"})
```

What happens?

- a) Atmos runs `ai exec` with `--f=json --format=text` and then fails on the unknown `--f` flag
- **b) The call raises an argument error before running, because both keys resolve to `--format`** <-
- c) Atmos runs the command with `--format=text`, because the later dictionary key wins
- d) Atmos runs the command with `--format=json`, because shorthand keys take precedence

> **Explanation:** Flag keys are resolved against the selected subcommand, so the registered shorthand `f` maps to
> `--format`, and two keys that resolve to the same flag produce a duplicate-flag argument error before the command
> runs. The shorthand is not emitted literally, and keys are processed in sorted order with no last-key or
> shorthand-wins rule.

---

### Question 31
<!-- objective: 4.2 -->

Which TWO statements about the tool list an MCP client receives from `atmos mcp start` are true? (Select TWO)

- **a) By default it includes `atmos_list_commands` and `atmos_command_help`, which read the CLI command tree** <-
- **b) The stdio and http transports return the same tool list for the same configuration** <-
- c) `ai.tools.allowed: []` exposes no tools at all, because an empty list matches nothing
- d) The tools of the external servers under `mcp.servers` are re-exported with the Atmos tools
- e) Each skill installed with `atmos ai skill install` adds a matching tool to the list

> **Explanation:** By default the registry includes the command-tree tools `atmos_list_commands` and
> `atmos_command_help`, and it is built once before the transport is chosen, so stdio and http serve the same set.
> An empty or unset `ai.tools.allowed` list registers every tool, external servers are bridged only into `atmos ai`
> commands, and skills are knowledge files, not MCP tools.

---

### Question 32
<!-- objective: 1.4 fixture: q0152 -->

Which TWO statements about `atmos ai sessions export` and `atmos ai sessions import` are true? (Select TWO)

- **a) `atmos ai sessions export s1 --output notes.txt` writes the checkpoint as JSON** <-
- **b) A checkpoint exported to `review.md` cannot be read back by `atmos ai sessions import`** <-
- c) Without `--output`, the checkpoint is printed to stdout for piping
- d) The checkpoint stores the provider API key so the importer can resume at once
- e) With `--format yaml --output s1.json`, the `.json` extension wins and JSON is written

> **Explanation:** Without `--format`, the format comes from the file extension, and an unknown extension such as
> `.txt` falls back to JSON; import reads only `.json`, `.yaml` and `.yml` checkpoints, so a Markdown export is for
> reading only. The `--output` flag is required, no API keys or credentials are stored, and an explicit `--format`
> is used before the extension.

---

### Question 33
<!-- objective: 1.3 -->

A project uses Anthropic with project instructions enabled:

```yaml
ai:
  enabled: true
  default_provider: anthropic
  tools:
    enabled: true
  instructions:
    enabled: true
    file: ATMOS.md
  providers:
    anthropic:
      model: claude-sonnet-4-6
      cache:
        cache_system_prompt: false
        cache_project_instructions: true
```

In `atmos ai chat`, which content is cached?

- a) Nothing, because a `cache` block without `enabled: true` turns prompt caching off
- b) Only ATMOS.md; the system prompt is never cached, since `cache_system_prompt` is `false`
- **c) ATMOS.md and the system prompt before it, since a marker caches everything up to its block** <-
- d) Neither: Anthropic caches prompts automatically and ignores the `cache` block entirely

> **Explanation:** For Anthropic and Bedrock, these settings place cache markers, and a marker caches everything up to
> and including its block, so the ATMOS.md marker also covers the system prompt before it. A `cache` block that omits
> `enabled` keeps caching on, and it is OpenAI, Gemini, Grok and Azure that cache automatically and ignore the block.

---

### Question 34
<!-- objective: 5.2 fixture: q0154 -->

A project declares an external stdio server named `pricing`. Which TWO commands never start an external MCP
server process? (Select TWO)

- **a) `atmos mcp list`** <-
- b) `atmos mcp status`
- **c) `atmos mcp export`** <-
- d) `atmos mcp tools pricing`
- e) `atmos mcp test pricing`

> **Explanation:** `atmos mcp list` only reads the configuration and shows every server as `stopped`, and
> `atmos mcp export` only writes a client config file from `mcp.servers`. The status command starts each server,
> pings it and stops it, the tools command starts a server to list its tools, and the test command starts it to run
> the handshake, tool and ping checks.

---

### Question 35
<!-- objective: 3.3 -->

A CI job sets `ANTHROPIC_API_KEY` and `CI_OPENAI_TOKEN`, and neither value matches a built-in secret pattern. The
configuration reads both:

```yaml
ai:
  providers:
    anthropic:
      api_key: !env ANTHROPIC_API_KEY
    openai:
      api_key: !env CI_OPENAI_TOKEN
```

The job runs `atmos describe config`, and its output goes to the build log. Which statement is true?

- a) Both keys are masked, because every value under `ai.providers` is masked in the output
- **b) Only the Anthropic key is masked, because Atmos registers that variable's value itself** <-
- c) Neither key is masked until both values are added to `settings.terminal.mask.literals`
- d) Both keys are masked, because any value that `!env` reads is registered with the masker

> **Explanation:** Atmos registers the values of a fixed set of environment variables with its masker, including
> `ANTHROPIC_API_KEY`, the AWS credentials and common CI tokens, so that value is masked wherever it appears.
> `CI_OPENAI_TOKEN` is not in that set, so a value that matches no secret pattern is printed as is; neither the
> `ai.providers` section nor the `!env` function masks values on its own.

---

### Question 36
<!-- objective: 6.2 -->

An editor fails to connect to `atmos lsp start --transport stdio`, and the editor's own LSP log shows nothing
useful. How do you capture Atmos's debug logs without breaking the connection?

- **a) Configure the editor to run `ATMOS_LOGS_LEVEL=Debug atmos lsp start --transport stdio 2>atmos-lsp.log`** <-
- b) Configure the editor to run `ATMOS_LOGS_LEVEL=Debug atmos lsp start --transport stdio >atmos-lsp.log`
- c) Read `.atmos/lsp.log`, which the server writes automatically when the log level is Debug
- d) Set `logs.file: /dev/stdout` so that the logs appear next to the protocol messages

> **Explanation:** In stdio mode, stdout is the protocol channel, so the startup banner and logs go to stderr, and
> redirecting stderr with a raised log level captures them. Redirecting stdout or sending logs to stdout breaks the
> protocol stream, and the server writes no log file unless stderr is redirected.

---

### Question 37
<!-- objective: 3.3 -->

A team sends web searches through an internal proxy, and `SEARCH_KEY` holds a valid API key:

```yaml
ai:
  web_search:
    enabled: true
    google_api_key: !env SEARCH_KEY
    google_cse_id: "a1b2c3d4"
    google_base_url: http://search-proxy.internal:8080/customsearch/v1
```

The AI calls the `web_search` tool and the user approves it. What happens?

- a) Atmos sends the query to Google through the proxy, with the API key in a request header
- b) Atmos rejects the proxy URL and falls back to DuckDuckGo for this search
- **c) The search fails, because the key would travel in the query string over cleartext http** <-
- d) Atmos uses DuckDuckGo, because Google also needs `ai.web_search.provider: google`

> **Explanation:** Google Custom Search is used when both the API key and the engine id are set, and because the key
> travels in the query string, `google_base_url` must use `https://` unless the host is a loopback address, so this
> search fails. There is no fallback to DuckDuckGo after the URL is rejected, the key is not sent in a header, and
> no `provider` key selects the engine.

---

### Question 38
<!-- objective: 4.4 -->

An engineer runs `atmos mcp start` and gets this error, although `atmos.yaml` has `mcp.enabled: true` and
`settings.experimental: disable`:

```text
Error: experimental command is disabled
```

What fixes it?

- **a) Set `settings.experimental` to `warn`, `warn-daily` or `silence`, or override it with `ATMOS_EXPERIMENTAL`** <-
- b) Pass `--transport stdio` explicitly, because the gate applies only to the http transport
- c) Set `settings.experimental: error`, which runs the command after printing a notice
- d) Add `ai.enabled: true`, because the gate is enforced only while AI is disabled

> **Explanation:** In `disable` mode, Atmos stops experimental commands before they run, whatever `mcp.enabled`
> says; `warn`, `warn-daily` (the default) and `silence` let them run, and the `ATMOS_EXPERIMENTAL` variable
> overrides the file setting. The `error` mode also exits with an error, and the gate depends on neither the
> transport nor `ai.enabled`.

---

### Question 39
<!-- objective: 4.4 -->

A project's Claude Code config registers the Atmos MCP server under the key `infra` (running `atmos mcp start`). A
Claude Code subagent lists `atmos_list_stacks` in its `tools:` field, but it cannot use the tool. What fixes it?

- a) Keep the bare name `atmos_list_stacks` and restart Claude Code so that it resolves the server
- b) Use `mcp__atmos__atmos_list_stacks`, because the prefix always names Atmos itself
- **c) Use `mcp__infra__atmos_list_stacks`, matching the server key in the client config** <-
- d) Use `mcp.infra.atmos_list_stacks`, with dots between the server and the tool name

> **Explanation:** Claude Code subagents reference MCP tools as `mcp__<server-name>__<tool-name>`, where the server
> name is the key of the entry in the client config, here `infra`. A bare tool name does not resolve, the prefix
> follows the configured key rather than always being `atmos`, and the separators are double underscores.

---

### Question 40
<!-- objective: 1.4 fixture: q0160 -->

Sessions are enabled and no session named `net-audit` exists. An engineer runs
`atmos ai exec --session net-audit "Audit the network stacks"`, later `atmos ai chat --session net-audit`, and the
next day plain `atmos ai chat`. Which describes the result?

- a) The exec run fails with "session not found", because sessions must first be created in chat
- b) Exec creates `net-audit`, but chat cannot open it, because exec sessions are stored apart
- c) Chat resumes `net-audit`, and the later plain `atmos ai chat` reopens it as the latest session
- **d) Exec creates `net-audit`, chat resumes it, and plain `atmos ai chat` starts a new session** <-

> **Explanation:** A `--session` name that does not exist yet is created, and chat, ask and exec share the same
> session storage and look sessions up by name, so chat continues the exec conversation. Chat without `--session`
> creates a new session with a generated `session-YYYYMMDD-HHMMSS` name instead of reopening the latest one.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a | 2 | c | 3 | a |
| 4 | b | 5 | b | 6 | a,c,e |
| 7 | a,b | 8 | a | 9 | a,b,d |
| 10 | b | 11 | c | 12 | c |
| 13 | c | 14 | d | 15 | b |
| 16 | d | 17 | d | 18 | a |
| 19 | b | 20 | d | 21 | d |
| 22 | a | 23 | c | 24 | d |
| 25 | a | 26 | b | 27 | b |
| 28 | d | 29 | a | 30 | b |
| 31 | a,b | 32 | a,b | 33 | c |
| 34 | a,c | 35 | b | 36 | a |
| 37 | c | 38 | a | 39 | c |
| 40 | d | | | | |

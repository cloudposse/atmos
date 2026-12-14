# Atmos Certified Specialist - AI & MCP (ACS-AI-001) - Practice Exam 3 - Full Exam Simulation (40 Questions)

## Exam Information

- **Time Limit:** 80 minutes
- **Passing Score:** 750/1000
- **Question Count:** 40
- **Question Types:** Multiple choice (single and multi-select)

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that many answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 1.1 -->

A team uses the `anthropic` API provider with tools enabled. A nightly job runs
`atmos ai exec "Audit the IAM roles in every region of every account"`, and the run ends with
`exceeded maximum tool execution iterations (25)`. Which change lets the run finish?

- **a) Raise `ai.max_tool_iterations` above 25** <-
- b) Raise `ai.providers.anthropic.max_tokens` so that each reply can carry more tool calls
- c) Set `ai.providers.anthropic.max_turns: 60` to allow more agent turns per request
- d) Raise `ai.timeout_seconds` so that the tool loop has more time to finish

> **Explanation:** When Atmos runs the tool loop itself (API providers in `ask` and `exec`), each request may do at
> most `ai.max_tool_iterations` tool rounds, 25 by default, and the docs suggest raising it for queries such as an IAM
> audit across many regions. `max_tokens` limits the length of one reply, not the number of tool rounds. `max_turns`
> is a Claude Code CLI setting for Claude's own agent loop, and the error reports a count limit, not a timeout.

---

### Question 2
<!-- objective: 2.1 -->

After it prints an answer, `atmos ai ask` can offer a "Follow up?" prompt that keeps the earlier questions and
answers as context. Which THREE conditions must all hold for that prompt to appear? (Select THREE)

- **a) Standard input is a terminal** <-
- b) `ai.sessions.enabled` is `true` in `atmos.yaml`
- **c) Standard output is a terminal** <-
- d) A `--session` name is passed on the command line
- **e) The command is not running in a CI environment** <-
- f) `ai.tools.enabled` is `true`, so that the follow-up can call tools

> **Explanation:** The follow-up prompt appears only when both stdin and stdout are terminals and the process is not
> running in CI, so pipes and scripts get the answer and exit. Follow-ups keep the history in memory for the run, so
> they need neither persistent sessions nor a `--session` name. Tool settings are unrelated: follow-ups also work
> with tools turned off.

---

### Question 3
<!-- objective: 6.1 fixture: q0083 -->

A developer wants the `atmos-stacks` skill available in every project on their laptop, both for GitHub Copilot in
VS Code and for Codex. Which statement about `atmos ai skill install` is correct?

- a) `--client codex --scope user` merges the skill into `~/.codex/AGENTS.md`
- b) `--client vscode --scope user` copies the skill to `~/.vscode/skills/`
- **c) `--client vscode --scope user` copies it to `~/.copilot/skills/`, and Codex is not a supported client** <-
- d) `--client vscode --scope user` copies the skill to `~/.github/skills/`, mirroring the project path

> **Explanation:** Skill distribution supports three clients only: `claude-code`, `vscode` (VS Code and GitHub
> Copilot) and `gemini`. At user scope the VS Code copy goes to Copilot's personal folder `~/.copilot/skills/`, while
> the project-scope copy goes to `.github/skills/`. Codex is not a supported target, and neither `~/.vscode/skills/`
> nor `~/.github/skills/` is used.

---

### Question 4
<!-- objective: 2.1 -->

In a terminal, a developer runs `atmos ai ask "Which stacks deploy the vpc component?" > answer.md`. What does
`answer.md` contain when the command finishes?

- **a) Only the rendered answer; the spinner and any prompts go to stderr** <-
- b) Nothing, because `ask` writes its answer to stderr like other UI text
- c) The answer plus the "Thinking..." spinner text, since both go to stdout
- d) A JSON document, because `ask` switches to JSON when stdout is redirected

> **Explanation:** `atmos ai ask` prints the rendered Markdown answer on stdout (the data channel), while the progress
> spinner, notices and approval prompts go to stderr, so redirecting or piping stdout captures only the answer. The
> answer is not UI text on stderr, and the spinner never reaches stdout. `ask` has no output-format option: only
> `atmos ai exec` has `--format`.

---

### Question 5
<!-- objective: 2.2 -->

In `atmos ai chat` with the `anthropic` provider and `ai.tools.enabled: true`, a user has been analyzing the stack
layout with the `atmos-stacks` skill. To start refactoring, they press Ctrl+A and select `atmos-components`. What
happens?

- a) Chat starts a new session with an empty history, because each skill keeps its own conversation
- b) The new skill takes effect only after the user quits and starts `atmos ai chat` again
- **c) The next message uses the new skill's system prompt, and the conversation continues** <-
- d) The new skill's prompt is appended after the previous skill's prompt for the rest of the chat

> **Explanation:** Selecting a skill in the picker switches it at once: the chat adds a "Switched to skill" notice
> and builds the system prompt from the current skill on every request, so the next message uses it while the
> conversation on screen continues. Switching does not clear the history or need a restart. The selected skill's
> system prompt replaces the previous one instead of being appended to it.

---

### Question 6
<!-- objective: 4.1 -->

A team needs to reach `atmos mcp start --transport http` from other machines on the network. Which TWO measures
follow the Atmos documentation for protecting the endpoint? (Select TWO)

- **a) Put a reverse proxy such as nginx or Caddy with TLS and authentication in front of it** <-
- b) Start it with `--auth-token <secret>` so that every client must send that token in a header
- **c) Keep it bound to `localhost` and forward the port to clients over an SSH tunnel** <-
- d) Bind it with `--host 0.0.0.0`, which limits connections to the local machine
- e) Rely on the TLS that the server enables by itself whenever `--transport http` is used

> **Explanation:** The HTTP transport has no built-in authentication or encryption, so the docs call for
> network-level protection such as a reverse proxy with TLS and authentication, or an SSH tunnel to a server bound to
> `localhost`. `atmos mcp start` has only `--transport`, `--host` and `--port`, so there is no token flag. Binding
> `0.0.0.0` listens on every interface, which is the opposite of limiting access, and the server never adds TLS.

---

### Question 7
<!-- objective: 4.1 fixture: q0087 -->

A developer adds this to `atmos.yaml` and configures Claude Desktop to run `atmos mcp start`:

```yaml
ai:
  enabled: true
  default_provider: anthropic
```

There is no `mcp` section. What does `atmos mcp start` do?

- a) Starts on stdio and serves the Atmos tools, because `ai.enabled: true` also enables the MCP server
- **b) Exits with "MCP server is not enabled", because `mcp.enabled` is unset and treated as `false`** <-
- c) Starts on stdio with an empty tool list until `mcp.enabled: true` is added
- d) Starts on HTTP port 8080, because no transport is configured under `mcp`

> **Explanation:** The MCP server is opt-in: `mcp.enabled` is treated as `false` until it is set, and enabling AI
> does not turn it on, so that AI chat features never expose an MCP endpoint by accident. The command exits with an
> error and a hint to set `mcp.enabled`, instead of starting with no tools. The default transport is stdio, and HTTP
> is used only with `--transport http`.

---

### Question 8
<!-- objective: 2.3 fixture: q0088 -->

A CI job exports `ATMOS_AI_FORMAT=yaml` and runs `atmos ai exec "Summarize drift in prod"`. What happens?

- a) Exec prints YAML, because `ATMOS_AI_FORMAT` accepts the formats that `describe` commands accept
- **b) Exec rejects the value as an input error; only `text`, `json` and `markdown` are valid** <-
- c) Exec ignores the unknown value and prints its default `json` output
- d) Exec ignores the unknown value and falls back to plain `text` output

> **Explanation:** `--format` (also `ATMOS_AI_FORMAT`) accepts only `text`, `json` and `markdown`, and an invalid
> value from the flag or the environment is rejected as an input error before any AI work starts. Exec has no YAML
> output. The default format is `text`, not `json`, and an unknown value never falls back silently.

---

### Question 9
<!-- objective: 4.2 -->

A team enables the Atmos MCP server without setting `ai.tools.allowed` and connects Cursor to it. Which tools does
Cursor see in the server's tool list?

- a) Only the nine tools that are listed on the MCP Server docs page
- b) Every read tool, while write tools are always hidden from MCP clients
- c) Read tools only, unless the server is started with an `--allow-write` flag
- **d) The full Atmos AI tool set, write and execution tools included** <-

> **Explanation:** The MCP server registers tools through the same factory as `atmos ai chat`, so it exposes the full
> tool set, including tools such as `write_stack_file`, `atmos_config_set` and `execute_bash_command`. The nine tools on
> the MCP Server page are a sample, write tools are not hidden from MCP, and there is no `--allow-write` flag. To expose
> only read tools, narrow the set with `ai.tools.allowed`.

---

### Question 10
<!-- objective: 4.2 -->

Through the Atmos MCP server, an assistant calls `atmos_auth_whoami` while the user's SSO session has expired. What
does the tool's documented design guarantee?

- a) It opens the SSO browser flow so that the user can sign in again
- b) It returns the access key and session token so that the client can call AWS
- c) It calls the `atmos_auth_login` tool first and then reports the identity
- **d) It reports the status without an interactive login and never returns raw credentials** <-

> **Explanation:** `atmos_auth_whoami` and `atmos_auth_list` are inspection tools: they use cached credentials or
> non-interactive chain resolution, never start an SSO prompt or browser flow, and never return credential material.
> The whoami result holds fields such as identity, provider, validity, account and expiration, not keys. There is no
> `atmos_auth_login` tool, so the user logs in with `atmos auth login` in a terminal.

---

### Question 11
<!-- objective: 2.3 -->

A pipeline parses each JSON document that `atmos ai exec --format json` prints, for runs that succeed and runs that
fail. Which THREE top-level keys are present in every such document? (Select THREE)

- **a) `success`** <-
- b) `tool_calls`
- **c) `tokens`** <-
- d) `error`
- **e) `metadata`** <-
- f) `exit_code`

> **Explanation:** Every JSON result has `success`, `response`, `tokens` (prompt, completion and total, even when
> zero) and `metadata` (model, provider, duration and timestamp). `tool_calls` is omitted when no tool ran, and `error`
> appears only when `success` is false. There is no `exit_code` key: the exit status is only the process exit code.

---

### Question 12
<!-- objective: 2.3 -->

A job runs `atmos ai exec "Review the prod stacks" --output review.json` and the run succeeds. What does
`review.json` contain?

- **a) Plain text, because the format comes only from `--format`, which defaults to `text`** <-
- b) JSON, because exec chooses the format from the `.json` file extension
- c) JSON appended to any earlier content, because `--output` never truncates a file
- d) Markdown, because exec writes Markdown whenever `--output` is given

> **Explanation:** `--output` only redirects the formatted result to a file; the format still comes from `--format`,
> whose default is `text`, so a `.json` name does not produce JSON. Choosing a format from the extension is a feature
> of `atmos ai sessions export`, not exec. The file is created fresh (truncated), and `--output` does not switch the
> format to Markdown.

---

### Question 13
<!-- objective: 5.1 fixture: q0093 -->

`atmos.yaml` declares two external MCP servers:

```yaml
mcp:
  servers:
    docs:
      command: uvx
      args: ["awslabs.aws-documentation-mcp-server@latest"]
    legacy:
      type: sse
      url: https://mcp.internal.example.com/sse
```

`atmos validate schema` passes. What does `atmos mcp list` do?

- a) Lists both servers, because `sse` is accepted for legacy remote servers
- b) Lists both servers, and `legacy` shows the status `error` until it is started
- c) Lists only `docs` and skips `legacy` with a warning about its transport
- **d) Fails with "invalid transport type"; only `stdio` and `http` are supported** <-

> **Explanation:** An external server uses either `stdio` (a local subprocess) or `http` (Streamable HTTP to a URL);
> any other `type` is rejected when the server list is parsed. The schema check and `describe config` still accept the
> entry, but `atmos mcp list` and the other management commands fail with "invalid transport type". The command does
> not skip the bad entry or list it with an error status.

---

### Question 14
<!-- objective: 1.1 -->

A project has 40 small stack files and this AI configuration:

```yaml
ai:
  enabled: true
  send_context: true
  max_context_files: 5
  context:
    enabled: true
    auto_include: ["stacks/**/*.yaml"]
    max_files: 30
```

How many files does `atmos ai ask` include as stack context?

- a) 5, because `max_context_files` caps every source of stack context
- **b) 30, because `max_context_files` applies only to the stack-file fallback** <-
- c) 35: the 30 discovered files plus 5 files from the stack-file fallback
- d) 40, because `context.max_files` applies only together with `max_size_mb`

> **Explanation:** Atmos first runs automatic discovery with `context.auto_include`, capped by `context.max_files`
> (and `max_size_mb`), and returns those files alone when it finds any. Only when discovery yields nothing does it fall
> back to reading the stacks folder, capped by `max_context_files` and `max_context_lines`. The two sources are never
> combined, and `max_files` limits discovery on its own.

---

### Question 15
<!-- objective: 4.3 -->

A team wants every developer who clones the repository to get the Atmos MCP server in Claude Code from a file kept
in Git. Which file do they commit?

- **a) `.mcp.json` at the project root, with `mcpServers.atmos` running `atmos mcp start`** <-
- b) `.claude/mcp.json`, the folder Claude Code reads for project MCP servers
- c) `~/.claude.json`, copied into the repository so it travels with the code
- d) `claude_desktop_config.json` at the project root, which Claude Code also reads

> **Explanation:** Claude Code reads project-scoped servers from `.mcp.json` at the project root, which can be
> committed for the whole team, and `atmos mcp install --client claude-code` writes that file at project scope. The
> `.claude/` folder is only a detection signal, `~/.claude.json` is the per-user file in the home directory, and
> `claude_desktop_config.json` belongs to Claude Desktop.

---

### Question 16
<!-- objective: 5.1 fixture: q0096 -->

`atmos.yaml` declares this server, and `BILLING_MCP_REGION` is not set in the shell:

```yaml
mcp:
  servers:
    billing:
      command: uvx
      args: ["awslabs.billing-cost-management-mcp-server@latest"]
      env:
        AWS_REGION: !env BILLING_MCP_REGION us-west-2
```

Which value of `AWS_REGION` does the server process receive?

- a) The literal text `!env BILLING_MCP_REGION us-west-2`, because YAML functions run only in stack manifests
- b) An empty string, because `!env` ignores its default value inside `mcp.servers`
- **c) `us-west-2`, resolved when Atmos loads `atmos.yaml`** <-
- d) None, because loading `atmos.yaml` fails when the variable is unset

> **Explanation:** Atmos YAML functions such as `!env`, `!exec`, `!repo-root` and `!cwd` work in `mcp.servers.<name>.env`
> and are evaluated while `atmos.yaml` is loaded, so `describe config` already shows the resolved value. With the
> variable unset, `!env` uses its default. Nothing is passed through as literal function text, and an unset variable
> with a default does not fail config loading.

---

### Question 17
<!-- objective: 5.2 -->

One of five configured MCP servers cannot start. What does `atmos mcp status` show for it, and how do you see the
whole failure message?

- a) No row, because failed servers are left out of the table; `atmos mcp list` shows them
- b) A row with the status `degraded`; the full error goes only to the debug log
- c) A row with the status `error`; `atmos mcp test <name>` prints the same shortened text
- **d) A row with the status `error` and a short reason; `atmos mcp test <name>` prints the full error** <-

> **Explanation:** `atmos mcp status` prints a row for every server, and a server that fails to start shows `error`,
> `0` tools and a shortened reason appended to its description. `atmos mcp test <name>` checks each stage (start,
> handshake, tools, ping) and then prints the complete error message. `degraded` means the server started but did not
> answer the ping, and the error is not hidden in the debug log.

---

### Question 18
<!-- objective: 1.2 -->

A team sets `default_provider: bedrock` without a `model`. Their IAM policy allows `bedrock:InvokeModel` only on the
foundation-model ARN of `anthropic.claude-sonnet-4-5-20250929-v1:0`, and requests now fail with AccessDenied. What is
the cause?

- a) The region in `base_url` does not match the region in the policy's ARN
- **b) The default is now the global profile `global.anthropic.claude-sonnet-5`, which the policy does not allow** <-
- c) The policy also needs the inference-profile ARN; that single extra resource is enough
- d) The `anthropic.` prefix routes across regions, so every region's model ARN must be listed

> **Explanation:** Without a `model`, Atmos uses the global cross-region inference profile
> `global.anthropic.claude-sonnet-5`; older versions defaulted to the foundation model the policy names. Global
> inference needs `bedrock:InvokeModel` on three resources: the inference profile and the foundation model in the
> region, and the global foundation model. The alternative is to set `model` to an ID the policy already allows. The
> `global.` prefix routes across regions, while `anthropic.` targets one region.

---

### Question 19
<!-- objective: 1.3 -->

`atmos.yaml` sets `ai.instructions.enabled: true` and `ai.instructions.file: ATMOS.md`, but the repository has no
`ATMOS.md` yet. Which statement is correct?

- **a) The team writes ATMOS.md; Atmos only reads it and never creates or edits it** <-
- b) `atmos ai chat` creates a template ATMOS.md the first time it runs
- c) Atmos appends what it learns in each chat to a section of ATMOS.md
- d) `atmos mcp install` adds a section describing the Atmos MCP tools to ATMOS.md

> **Explanation:** ATMOS.md is written and maintained by the team: Atmos only checks for the file and reads it, and a
> missing file is simply skipped. No command creates a template, no chat appends learnings to it, and
> `atmos mcp install` writes MCP client configuration files, not ATMOS.md.

---

### Question 20
<!-- objective: 1.3 -->

Project instructions are enabled with `file: ATMOS.md`, tools are enabled and the provider is `anthropic`. While
`atmos ai chat` is open, a developer adds a new naming rule to ATMOS.md. When does the chat use the new rule?

- a) On the next message, because chat rereads ATMOS.md before each request
- **b) After a new `atmos ai chat` is started; a running chat keeps what it loaded** <-
- c) Only after the session database under `.atmos/sessions` is deleted
- d) After the user switches skills with Ctrl+A, which reloads the project instructions

> **Explanation:** `atmos ai chat` loads ATMOS.md once, when the chat starts, so edits made while it runs are seen
> only by the next chat. It does not reread the file per message, and switching skills changes only the skill
> prompt. Sessions store messages, not ATMOS.md, so deleting the session database is unnecessary.

---

### Question 21
<!-- objective: 4.3 -->

`mcp.servers` has a stdio server `local-tools` without a `cwd`, and an `http` server `pro`. A developer runs
`atmos mcp install --scope user --client cursor`. What does Atmos write differently than at project scope?

- **a) It adds the project's absolute path as `cwd` to `local-tools` only** <-
- b) Nothing, so both servers start in whatever folder Cursor was launched from
- c) It adds the project's absolute path as `cwd` to both `local-tools` and `pro`
- d) It writes `cwd: .` on each entry so it resolves next to Cursor's user config file

> **Explanation:** A user-level client config is not stored with the project, so at user scope Atmos sets `cwd` to the
> absolute project base path on every stdio entry that has none, letting the spawned server find the right
> `atmos.yaml`. HTTP entries spawn no process and are left unchanged. Project-scope entries get no added `cwd`, and a
> relative `cwd` is never written.

---

### Question 22
<!-- objective: 1.4 -->

With `ai.sessions.enabled: true` and no `ai.sessions.path`, where are saved AI conversations kept, and what do they
hold?

- a) In one JSON file per session under `~/.atmos/sessions/`, together with the API key used
- b) At the AI provider, while Atmos keeps only the session IDs under `.atmos/sessions/`
- c) In `~/.atmos/sessions.db`, a database shared by every project on the machine
- **d) In `.atmos/sessions/sessions.db` in the project: messages and metadata, never API keys** <-

> **Explanation:** Sessions live in one local SQLite database, `sessions.db`, inside `ai.sessions.path` (default
> `.atmos/sessions`, resolved from the project base path). It holds messages, responses and metadata such as name,
> timestamps, provider and model, and never API keys or credentials. Conversations are not kept by the provider, and
> backup means copying that one file.

---

### Question 23
<!-- objective: 3.1 -->

With `ai.tools.mode: yolo`, the model asks the `read_file` tool for the path `../../.aws/credentials`. What happens?

- a) The file is read, because yolo mode skips every check
- **b) The call is refused, because `read_file` reaches only files under the Atmos base path** <-
- c) The user is prompted once, and the file is read after approval
- d) The file is read, because path protection applies only to write tools

> **Explanation:** File tools enforce path traversal protection inside the tool itself: `read_file`, `edit_file` and
> `search_files` stay under the Atmos base path, and the stack and component tools under their own folders. Yolo mode
> only skips the permission checker, so the path check still refuses the call with an access-denied error. No prompt
> can lift it, and read tools are confined as well as write tools.

---

### Question 24
<!-- objective: 3.2 -->

A team runs `atmos ai ask` with the `anthropic` provider and this configuration:

```yaml
ai:
  enabled: true
  tools:
    enabled: true
    mode: require_confirmation
    allowed:
      - "atmos_describe_*"
      - "atmos_stack_config_*"
```

Which TWO statements are true for this run? (Select TWO)

- **a) `read_file` and `execute_bash_command` are not registered, so the AI cannot call them** <-
- **b) `atmos_stack_config_set` runs without a confirmation prompt** <-
- c) `atmos_stack_config_set` still prompts, because tools that write manifests always need confirmation
- d) An "Always allow" for `read_file` saved earlier in `.atmos/ai.settings.local.json` makes it callable again
- e) `atmos_config_set` stays available but prompts before every call

> **Explanation:** A non-empty `allowed` list is both a registration filter and an auto-approve list, and a trailing
> `*` matches by name prefix. Tools that match no pattern, such as `read_file`, `execute_bash_command` and
> `atmos_config_set`, are not registered at all, and a saved decision cannot bring back a tool that does not exist in
> the session. Matching tools, including the write tool `atmos_stack_config_set`, run without a prompt.

---

### Question 25
<!-- objective: 2.4 -->

A command runs with the global `--ai` flag and a working AI configuration. In which case does Atmos skip the
analysis without contacting the provider?

- **a) The command succeeds and prints nothing to stdout or stderr** <-
- b) The command fails and writes no output of its own to stdout or stderr
- c) The command fails and prints only a short error message
- d) The command succeeds but prints only warnings to stderr

> **Explanation:** The analysis is skipped only when there is nothing to analyze: a successful command whose stdout and
> stderr are empty or whitespace. A failed command is always analyzed, even with no output, because the error is added
> to the captured stderr and the prompt asks for an explanation and a fix. Warnings on stderr are output, so they are
> analyzed.

---

### Question 26
<!-- objective: 4.4 -->

`atmos mcp install` reports the Atmos server as `Added` in several clients. Which TWO follow-up steps does the
Atmos documentation give? (Select TWO)

- **a) In Cursor, switch the new server on in Settings -> MCP, because it is added turned off** <-
- **b) In Claude Code, start a fresh session, because it reads MCP config only at startup** <-
- c) In Zed, close and reopen the editor, because it reads its settings only at startup
- d) Nothing in a running Codex or Gemini CLI session, because it picks up new servers at once
- e) Nothing in Claude Desktop, because it reloads its config file on every change

> **Explanation:** Writing the config is only half the job: Cursor adds the server toggled off, so it must be switched
> on, and Claude Code (like Claude Desktop and Windsurf) reads MCP config only at startup. Zed is the client that
> watches its settings file and restarts the context server on save. Codex and Gemini CLI read their config when a
> session starts, so a running session needs to be replaced.

---

### Question 27
<!-- objective: 3.2 -->

With the `claude-code` provider, a user chose "Always allow" when Claude asked to run `atmos list stacks` through
its `Bash` tool. Later Claude asks to run `atmos describe stacks`. What happens?

- a) It runs without a prompt, because the saved rule covers the whole `Bash` tool
- **b) Atmos prompts, because the saved rule covers only the exact command approved** <-
- c) It runs without a prompt, because the rule covers every command starting with `atmos`
- d) Atmos prompts, because "Always allow" decisions last only for the current run

> **Explanation:** For Claude's `Bash` tool, "Always allow" saves a rule for the exact command, such as
> `Bash(atmos list stacks)` in `.atmos/ai.settings.local.json`, so a different command still prompts. The rule covers
> neither the whole tool nor a command prefix. Saved decisions persist in that local file across runs; Atmos's own
> tools and MCP tools are the ones remembered by bare tool name.

---

### Question 28
<!-- objective: 1.4 -->

A developer runs `atmos ai sessions export review --output review.json`, deletes four messages from the file to
remove sensitive text, and runs `atmos ai sessions import review.json`. What happens?

- **a) The import fails, because `statistics.message_count` no longer matches the messages** <-
- b) The import succeeds, and Atmos recounts the messages to correct the statistics block
- c) The import succeeds, because the statistics block is informational and ignored
- d) The import succeeds, but the session is stored without any of its messages

> **Explanation:** Import validates the checkpoint before it creates anything: the format version, the session name,
> provider and model, at least one message, and a `statistics.message_count` equal to the number of messages. A
> mismatch is an error, not something Atmos repairs or ignores. To trim messages, update the count as well.

---

### Question 29
<!-- objective: 3.2 -->

A team uses the `claude-code` provider and wants Claude's native `Bash` and `Edit` tools unavailable in
`atmos ai ask`. Which approach works?

- a) Set `ai.tools.enabled: false`, which turns off every tool of the provider
- b) Pass `--no-tools`, which removes Claude's native tools for that run
- **c) Restrict them in Claude Code's own permission configuration** <-
- d) Omit `Bash` and `Edit` from the provider's `allowed_tools`, which disables unlisted tools

> **Explanation:** Claude approves some native tools itself and honors its preapprovals before asking Atmos, and those
> requests never reach Atmos's permission checker, so the docs say to restrict them in Claude Code's permission
> configuration. `ai.tools.enabled` and `--no-tools` control only Atmos's registered tool set. The provider's
> `allowed_tools` list only pre-approves the tools it names; leaving a tool off it does not disable that tool.

---

### Question 30
<!-- objective: 1.4 -->

A nightly script keeps calling `atmos ai exec --session nightly "..."` with this configuration:

```yaml
ai:
  enabled: true
  max_history_tokens: 40000
  sessions:
    enabled: true
    auto_compact:
      enabled: true
      trigger_threshold: 0.75
      preserve_recent: 10
```

The session grows past 200 messages, but no compaction ever happens. Why?

- **a) `trigger_threshold` is a fraction of `max_history_messages`, which is unset** <-
- b) Compaction starts at 75% of `max_history_tokens`, and 30000 tokens were never reached
- c) Compaction also needs `compact_ratio`, and without it no messages are selected
- d) Compaction starts only when the model's context window is 75% full

> **Explanation:** `trigger_threshold` is a fraction of `ai.max_history_messages`, and an unset value (0) means
> unlimited history, so compaction never triggers. It is not measured against tokens or the model's context window.
> `compact_ratio` has a default (0.4), so it does not need to be set.

---

### Question 31
<!-- objective: 6.2 fixture: q0111 -->

A developer configures an editor to run the Atmos language server. Which statement about `atmos lsp start` is
correct?

- a) `atmos lsp start --stdio` is how an editor selects the stdio transport
- b) With no flags it listens on TCP at `localhost:7777`
- c) `--transport websocket` listens on `localhost:8080` unless `--address` is set
- **d) With no flags it uses stdio; tcp and websocket listen on `localhost:7777` by default** <-

> **Explanation:** The default transport is `stdio`, where the editor launches the process and talks over stdin and
> stdout. `--transport tcp` or `--transport websocket` listens on `--address`, whose single default is
> `localhost:7777`; port 8080 appears only in examples. There is no `--stdio` flag: editors pass
> `--transport stdio` or nothing.

---

### Question 32
<!-- objective: 6.2 -->

Which statement describes when the Atmos language server publishes diagnostics?

- a) Only after a file is saved, so unsaved edits are not validated
- b) At startup, for every stack file in the repository, open or not
- **c) For open documents, on open, change and save; closing a file clears them** <-
- d) For open documents, and their problems stay listed after the file is closed

> **Explanation:** The server validates only documents the editor has open: it checks the full text on open, on every
> change (full-document sync) and on save, so unsaved edits are validated. When a document is closed it publishes an
> empty list, clearing its problems. It does not scan the repository for files that are not open.

---

### Question 33
<!-- objective: 2.4 -->

A CI job exports `ATMOS_AI=true`. Step 1 runs `atmos list stacks --ai=false`. Step 2 runs
`ATMOS_SKILL=atmos-terraform atmos terraform plan vpc -s prod --skill atmos-stacks`. Which statement is correct?

- a) Step 1 is analyzed, because `ATMOS_AI=true` overrides `--ai=false`
- **b) Step 1 is not analyzed; step 2 is analyzed with `atmos-stacks` only** <-
- c) Step 1 is not analyzed; step 2 uses both `atmos-terraform` and `atmos-stacks`
- d) Step 1 is not analyzed; step 2 fails, because `--skill` needs an explicit `--ai`

> **Explanation:** A command-line value wins over the environment: `ATMOS_AI` is read only when no `--ai` flag is
> present, so `--ai=false` turns analysis off. Any `--skill` flag replaces `ATMOS_SKILL` completely instead of merging
> with it. `--skill` needs AI analysis to be on, and `ATMOS_AI=true` satisfies that without an explicit flag.

---

### Question 34
<!-- objective: 5.3 -->

An `mcp.servers` entry sets `identity: billing-reader`. How does the server process get AWS credentials?

- a) Atmos appends `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` to the server's `args`
- b) The server must load an Atmos plugin that requests credentials over MCP
- **c) Atmos writes isolated credential files and sets `AWS_PROFILE` and related variables** <-
- d) Atmos reads the `billing-reader` profile from `~/.aws/config` and exports it

> **Explanation:** With `identity` set, Atmos authenticates through that Atmos Auth identity chain, writes isolated
> credential files under `~/.aws/atmos/<realm>/`, and injects `AWS_SHARED_CREDENTIALS_FILE`, `AWS_CONFIG_FILE`,
> `AWS_PROFILE` and `AWS_REGION` into the subprocess environment, so the server's AWS SDK finds them. Keys are not
> passed as arguments, no plugin is needed, and `identity` names an identity from the `auth` section, not an AWS CLI
> profile.

---

### Question 35
<!-- objective: 5.3 -->

A team switches `default_provider` from `anthropic` to `codex-cli` and runs `atmos ai ask` without `--mcp`.
`mcp.servers` lists five servers, two of them with an `identity` defined in the `ops` profile. Which statement is
correct?

- a) Atmos starts all five servers and exposes their tools to Codex as Atmos tools
- b) Smart routing still trims the server list before it reaches Codex
- c) Passing `--profile ops` to `atmos ai ask` is enough for the identity servers
- **d) Codex receives and starts the servers itself, and `ATMOS_PROFILE=ops` must be exported** <-

> **Explanation:** With a CLI provider, Atmos does not start or bridge the servers: it passes the configured servers
> to the CLI tool (for Codex, through its config file with backup and restore). Smart routing is skipped, so every
> server is passed. Identity-backed servers run through an `atmos auth exec` wrapper in the CLI's own process tree, so
> the docs require `ATMOS_PROFILE` to be exported in the shell.

---

### Question 36
<!-- objective: 5.3 -->

`mcp.servers.aws-docs` uses `command: uvx`. Developer machines do not have `uvx` on the PATH, but the project
pins `uv` in `.tool-versions` (aliased to `astral-sh/uv`) and the developers ran `atmos toolchain install`. What
happens when Atmos starts the server?

- a) It fails, because Atmos looks up `uvx` only on the system PATH
- **b) Atmos resolves `uvx` through the toolchain and puts its bin folder on the server PATH** <-
- c) Atmos installs the server's Python package into the toolchain instead of running `uvx`
- d) It fails unless the server entry also sets `toolchain: uv`

> **Explanation:** Atmos resolves an MCP server's `command` through the project's toolchain and prepends the toolchain
> bin directory to the server's PATH, so `uvx` works without being on the system PATH; without a toolchain the system
> PATH is used. Atmos resolves the `uv` binary, while `uvx` still fetches the server package. There is no `toolchain`
> key on a server entry.

---

### Question 37
<!-- objective: 4.4 fixture: q0117 -->

The repository root has a small `atmos.yaml` used by docs tooling that sets only `ai.enabled: true`. The Atmos
project lives in `infra/`, whose `atmos.yaml` sets `mcp.enabled: true` and `ai.enabled: true`. Claude Code is
launched from the repository root, and its entry runs `atmos` with the arguments `mcp start`. The server fails with
"MCP server is not enabled". What fixes it?

- a) Add an `mcp.servers.self` entry to `infra/atmos.yaml` so that the server can register itself
- b) Restart Claude Code so that it rereads the configuration in `infra/atmos.yaml`
- **c) Set the entry's `cwd` to the `infra` folder that holds the project's `atmos.yaml`** <-
- d) Rename the root `atmos.yaml`, so that Atmos searches the subfolders for one

> **Explanation:** The MCP server finds `atmos.yaml` from its own working directory like any Atmos command, so it loads
> the root file, where `mcp.enabled` is unset. Setting `cwd` to `infra` (or passing `--chdir infra`, or setting
> `ATMOS_CLI_CONFIG_PATH`) makes it load the project file. `mcp.servers` configures external servers, a restart changes
> nothing, and Atmos does not search subfolders for a config file.

---

### Question 38
<!-- objective: 6.2 -->

One developer uses Neovim on a laptop, and a colleague edits stack files in a browser-based editor. Which transports
does the Atmos LSP documentation recommend for them?

- a) `tcp` for Neovim, because Neovim cannot launch a stdio language server
- b) `websocket` for both, because it serves local and web-based editors alike
- c) `stdio` for both, with one running server process shared by the two editors
- **d) `stdio` for Neovim and `websocket` for the browser-based editor** <-

> **Explanation:** The docs map transports to use cases: `stdio` (the default) for a local editor that launches
> `atmos lsp start` itself, `tcp` for remote development or when stdio is not available, and `websocket` for web-based
> editors. Neovim's documented setup uses stdio. With stdio each editor launches its own process, so two editors do
> not share one server.

---

### Question 39
<!-- objective: 3.3 -->

Which TWO practices follow the Atmos documentation's guidance for AI provider API keys? (Select TWO)

- **a) Keep keys out of Git and reference them from the environment with `api_key: !env VAR`** <-
- **b) Rotate keys regularly, set spending limits, and monitor usage in the provider's dashboard** <-
- c) Commit the key in `profiles/ci/atmos.yaml` only, so that it is loaded only when the CI profile is active
- d) Put the key in ATMOS.md, so that every chat session can authenticate with the provider
- e) Store the key in `.atmos/ai.settings.local.json`, which Atmos reads together with the saved tool decisions

> **Explanation:** The security guidance says never to commit API keys, to reference them from environment variables,
> to rotate them, and to set spending limits and monitor usage. A key in a profile file is still committed to version
> control. ATMOS.md is project instructions sent to the provider as content, and `.atmos/ai.settings.local.json` holds
> only the saved Always allow and Always deny decisions.

---

### Question 40
<!-- objective: 3.3 -->

`atmos.yaml` enables AI and tools, and turns on web search with only these lines:

```yaml
ai:
  web_search:
    enabled: true
```

In `atmos ai chat`, the AI calls the `web_search` tool and the user approves the call. Where does the search query go?

- a) To the AI provider, which runs the search on its own servers and returns the results
- b) Nowhere outside the machine; Atmos searches a local index of the docs and repository
- **c) To DuckDuckGo, an external service, since no Google API key and engine ID are set** <-
- d) To Google Custom Search, which Atmos calls with the AI provider's API key

> **Explanation:** The `web_search` tool runs inside Atmos, not at the AI provider. Atmos uses Google Custom Search
> only when both `google_api_key` and `google_cse_id` are set; otherwise it sends the query to DuckDuckGo, which needs
> no key. Either way the query leaves the machine for a third-party search service, so teams should treat what the AI
> searches for as data that is sent outside.

---

## Answer Key

| # | Answer | # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|---|--------|
| 1 | a | 11 | a,c,e | 21 | a | 31 | d |
| 2 | a,c,e | 12 | a | 22 | d | 32 | c |
| 3 | c | 13 | d | 23 | b | 33 | b |
| 4 | a | 14 | b | 24 | a,b | 34 | c |
| 5 | c | 15 | a | 25 | a | 35 | d |
| 6 | a,c | 16 | c | 26 | a,b | 36 | b |
| 7 | b | 17 | d | 27 | b | 37 | c |
| 8 | b | 18 | b | 28 | a | 38 | d |
| 9 | d | 19 | a | 29 | c | 39 | a,b |
| 10 | d | 20 | b | 30 | a | 40 | c |

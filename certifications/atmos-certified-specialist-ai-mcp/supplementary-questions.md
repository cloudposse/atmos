# Atmos Certified Specialist - AI & MCP (ACS-AI-001) - Supplementary Questions (15 Questions)

These are advanced and edge-case questions. Take them after the four practice exams: they test the same objectives,
with harder details such as the target forms of `atmos mcp add`, non-interactive skill commands, the MCP server in a
container, allow-list patterns and tool names, what the MCP server publishes, questions from the `claude-code`
provider, the session picker, flag translation in `atmos.ai`, AI settings in profiles, MCP server routing, provider
auto-detection, the file validation tool, language server diagnostics, GitHub Models in CI and the confirmation
prompt, all under the `2026-12` edition.

> **Instructions:** Choose the best answer for each question. Questions marked (Select TWO) or (Select THREE)
> require that number of answers. Correct answers are in **bold** and marked with <-.

---

### Question 1
<!-- objective: 5.1 fixture: q0161 -->

A team wants to add a local stdio MCP server to `mcp.servers` with `atmos mcp add`. The server runs
`uvx acme.billing-mcp@latest --read-only` and needs the environment variable `BILLING_REGION=us-east-2`. Which
statement about the command is correct?

- **a) Quote the command as one argument; Atmos splits it into `command` and `args` and infers a name** <-
- b) Pass the command and its arguments as separate words; Atmos joins them into `command` and `args`
- c) Add `--name` as well, because only the built-in presets can be added without an explicit name
- d) Pass the variable with `--header "BILLING_REGION: us-east-2"`, since `--env` is for http servers

> **Explanation:** `atmos mcp add` takes at most one positional target, so a stdio command with arguments is
> quoted as one string, which Atmos splits on whitespace into `command` and `args`; separate words are rejected as
> too many arguments. Without `--name`, the server name is inferred from the package argument (or from the URL
> for an http target), so a name is not required. `--env KEY=VALUE` sets the environment of a stdio server, while
> `--header` (`-H`) adds HTTP headers for a remote server.

---

### Question 2
<!-- objective: 6.1 fixture: q0162 -->

A CI job without a terminal must install the bundled skill `atmos-terraform` and later remove an old skill
`legacy-review`, and neither command may wait for a prompt. Which pair of commands does this?

- a) `atmos ai skill install atmos-terraform --force` and `atmos ai skill uninstall legacy-review --yes`
- b) `atmos ai skill install atmos-terraform --yes` and `atmos ai skill uninstall legacy-review --yes`
- c) `atmos ai skill install atmos-terraform --force` and `atmos ai skill uninstall legacy-review --force`
- **d) `atmos ai skill install atmos-terraform --yes` and `atmos ai skill uninstall legacy-review --force`** <-

> **Explanation:** `install` (like `update`) skips its confirmation with `-y, --yes`; its `--force` only replaces
> modified owned copies and does not skip confirmation. `uninstall` has no `--yes` flag: its `-f, --force` skips the
> confirmation prompt (and allows deleting modified owned copies, never unowned destinations or symbolic links).
> Without a terminal both commands default to project scope.

---

### Question 3
<!-- objective: 4.1 fixture: q0163 -->

A team runs the Atmos MCP server in a Docker container started with `docker run -p 8080:8080 atmos-mcp`. Clients on
the host cannot connect. The image starts the server with this command:

```dockerfile
CMD ["atmos", "mcp", "start", "--transport", "http", "--port", "8080"]
```

Which command fixes the problem?

- a) `atmos mcp start --host 0.0.0.0 --port 8080`
- **b) `atmos mcp start --transport http --host 0.0.0.0 --port 8080`** <-
- c) `atmos mcp start --transport stdio --port 8080`
- d) `atmos mcp start --transport http --host 127.0.0.1 --port 8080`

> **Explanation:** The HTTP transport binds to `localhost` by default, which Docker port mapping cannot reach from
> outside the container, so the server must bind to `0.0.0.0`; the port mapping then controls external access.
> Without `--transport http` the server uses the default `stdio` transport, where `--host` and `--port` have no
> effect and there is no network listener at all. `127.0.0.1` is the same loopback address as the default.

---

### Question 4
<!-- objective: 4.2 -->

A team connects Claude Code to `atmos mcp start` and sets the following in `atmos.yaml`:

```yaml
ai:
  tools:
    allowed:
      - "atmos_*"
```

Which statement describes the tools the client sees?

- **a) `atmos_list_stacks` is listed; `describe_affected` and `read_stack_file` are not** <-
- b) Every Atmos tool is listed, because the pattern matches each tool that Atmos provides
- c) Every tool is listed with an added `atmos_` prefix, such as `atmos_read_stack_file`
- d) `describe_affected` is listed as well, because read-only tools are always registered

> **Explanation:** A non-empty `allowed` list controls registration, and a trailing `*` is a prefix match against
> each tool's exact name. Many Atmos tools have no `atmos_` prefix (`describe_affected`, `read_stack_file`,
> `read_file`, `search_files`, `get_template_context` and others), so they are not registered and the client never
> sees them. The MCP server publishes each tool under its own name without adding a prefix, and read-only tools
> are filtered like any other tool.

---

### Question 5
<!-- objective: 4.2 -->

A developer writes a custom MCP client for `atmos mcp start` and inspects what the server publishes. Which
description of the published capabilities is correct?

- a) Stack manifests as MCP resources that the client can browse, next to the Atmos tools
- b) The Atmos tools plus MCP prompt templates for tasks such as reviewing a plan
- **c) Only tools, each with a JSON input schema that lists any required parameters** <-
- d) Only tools, with every parameter declared as an untyped string in the schema

> **Explanation:** The Atmos MCP server registers each enabled Atmos tool with its name, description and a JSON
> input schema built from the tool's parameters, typed as string, integer, boolean, array or object, with the
> required parameters listed. It publishes no MCP resources (stack files are read through the `read_stack_file`
> tool) and no MCP prompt templates.

---

### Question 6
<!-- objective: 2.1 -->

A team runs `atmos ai ask` with the `claude-code` provider. During a run the AI stops and asks the user to choose
between options in a selection list before it continues. Which statement about these questions is correct?

- a) With `ai.tools.mode: allow`, Atmos picks the first option of each question on its own
- b) Listing the question tool in `ai.tools.blocked` stops the AI from asking such questions
- **c) Permission settings do not apply; without a terminal the AI continues on assumptions** <-
- d) Without a terminal, such as in CI, an unanswered question fails the run with an error

> **Explanation:** A question from the AI is not a tool permission request, so `ai.tools.mode`, `allowed` and
> `blocked` do not apply to it, and `mode: allow` does not answer it for the user. When no terminal is available,
> the AI is told that nobody can answer and carries on with reasonable assumptions instead of failing the run.

---

### Question 7
<!-- objective: 2.2 -->

In `atmos ai chat` with sessions enabled, a developer opens the session picker with Ctrl+L, selects an old session
and presses `d`. Which statement is correct?

- **a) Atmos asks for confirmation, and a confirmed delete removes the whole history for good** <-
- b) Atmos deletes the selected session at once, with no confirmation step in the picker
- c) Atmos hides the session, which can be restored later from the session database
- d) Atmos archives the session, and pressing `r` on it in the picker restores it

> **Explanation:** In the picker, `d` deletes the selected session only after a confirmation, and the deletion
> permanently removes all of that session's conversation history; it cannot be undone or restored. The `r` key
> renames the selected session inline, Enter switches to it, and Esc or `q` returns to the current chat.

---

### Question 8
<!-- objective: 2.5 -->

A Starlark script runs Atmos AI with this call:

```python
atmos.ai("ask", "List the admin roles",
         flags = {"no-tools": True, "mcp": ["aws-iam", "aws-billing"]})
```

Which TWO entries does the wrapper put in the argument list it passes to Atmos? (Select TWO)

- **a) `--no-tools` as a bare flag with no value** <-
- b) `--no-tools=true` as a flag with an explicit value
- **c) `--mcp=aws-iam` followed by a separate `--mcp=aws-billing`** <-
- d) `--mcp=aws-iam,aws-billing` as one comma-joined entry
- e) `--mcp` followed by the separate values `aws-iam` and `aws-billing`

> **Explanation:** In a `flags` dictionary, `True` becomes the bare flag and only `False` gets a value
> (`--no-tools=false`). A list repeats the flag once per element, each written with `=`, so it is never joined
> with commas; to pass a comma-separated value, give one string such as `"aws-iam,aws-billing"`. Values are always
> attached with `=`, never passed as separate arguments.

---

### Question 9
<!-- objective: 1.1 fixture: q0169 -->

A project has this `atmos.yaml` and a profile in `profiles/ci/atmos.yaml`:

```yaml
# atmos.yaml
ai:
  enabled: true
  default_provider: claude-code
  providers:
    claude-code:
      max_turns: 12
    openai:
      model: gpt-4o
      max_tokens: 3000
```

```yaml
# profiles/ci/atmos.yaml
ai:
  default_provider: openai
  providers:
    openai:
      max_tokens: 6000
```

What does `atmos describe config --profile=ci --format json --query .ai` show?

- a) `default_provider` is `openai`, and the `openai` entry holds only `max_tokens: 6000`
- b) `default_provider` is `openai`, and `providers` holds the `openai` entry only
- c) `default_provider` is `claude-code`, as profiles apply to `atmos ai` commands only
- **d) `openai` as default, with `model: gpt-4o` and `max_tokens: 6000`; `claude-code` is kept** <-

> **Explanation:** AI settings in a profile deep-merge into the base `ai` section, so the profile switches the
> default provider and raises `max_tokens` while `model: gpt-4o` and the `claude-code` entry stay. The profile's
> `providers` map does not replace the base map or the base `openai` entry. Profiles apply to every command,
> including `describe config`; without `--profile=ci` the default provider stays `claude-code`.

---

### Question 10
<!-- objective: 5.3 -->

A project uses the `anthropic` API provider with `ai.tools.enabled: true` and four servers under `mcp.servers`.
`mcp.routing` is not set in `atmos.yaml`. In which THREE situations does Atmos start every configured server instead
of a routed subset? (Select THREE)

- **a) `mcp.routing.enabled: false` is added to `atmos.yaml`** <-
- **b) `atmos ai chat` is started without the `--mcp` flag** <-
- **c) The routing call fails or returns no valid server names** <-
- d) `atmos ai ask --mcp aws-docs "Which S3 storage classes exist?"` is run
- e) `atmos ai ask --no-tools "Summarize the stacks in this repository"` is run
- f) `ai.tools.enabled` is changed to `false` before `atmos ai ask` is run

> **Explanation:** Routing is on by default, so all servers start only when it is disabled, when no question is
> known at start-up (`atmos ai chat` without `--mcp`), or when the routing call fails or names no valid server.
> `--mcp aws-docs` skips routing and starts only the named server. `--no-tools` and `ai.tools.enabled: false` skip
> tool initialization, so no external MCP server starts at all.

---

### Question 11
<!-- objective: 1.2 -->

A shared `atmos.yaml` sets `ai.enabled: true` and `default_provider: auto`, and it also configures an `openai`
provider with a model and an `api_key`. A developer has the `copilot` and `gemini` CLIs on `PATH`, but not `claude`
or `codex`. Which provider does Atmos use for this developer?

- a) `gemini-cli`, because Gemini CLI is preferred when several CLIs are installed
- b) `openai`, because a configured API provider with a key wins over CLI detection
- **c) `copilot-cli`, the first provider in the detection order with its binary found** <-
- d) None at first, because Atmos prompts the developer to choose between the two CLIs

> **Explanation:** With `default_provider` unset or `auto`, Atmos takes the first CLI provider whose default binary
> is on `PATH`, in the order `claude-code`, `codex-cli`, `copilot-cli`, `opencode`, `gemini-cli`, so `copilot-cli`
> wins over `gemini-cli`. The only API fallback is `anthropic`, used when no CLI binary is found, so a configured
> `openai` entry does not take part in detection. Detection is silent and never prompts.

---

### Question 12
<!-- objective: 3.1 -->

A developer asks Atmos AI to check the file `config/feature-flags.yaml` against the JSON Schema
`schemas/feature-flags.schema.json` and to report the line of each error. No LSP server is configured. Which tool
fits this request?

- a) `atmos_validate_stacks`
- b) `atmos_validate_schema`
- c) `atmos_validate_component`
- **d) `atmos_validate_file`** <-

> **Explanation:** `atmos_validate_file` validates one YAML file against a JSON Schema given by path or URI and
> reports each error with its line number, without an LSP server. `atmos_validate_stacks` validates all stack
> configurations, `atmos_validate_schema` validates `atmos.yaml` and the files mapped to schemas in its `schemas`
> registry, and `atmos_validate_component` validates a component in a stack with JSON Schema or OPA policies.

---

### Question 13
<!-- objective: 6.2 -->

A team edits `atmos.d/ai.yaml` and `stacks/deploy/prod.yaml` in an editor connected to `atmos lsp start`. Both
files are valid YAML. Which statement describes the Atmos-specific checks the language server runs on them?

- a) Both files are checked against the stack manifest JSON Schema
- **b) The fragment gets the `atmos.yaml` schema checks; the stack file gets structure checks** <-
- c) The fragment is skipped as partial; the stack file gets stack manifest JSON Schema checks
- d) Neither gets schema checks; only `atmos validate schema` reports configuration errors

> **Explanation:** The language server validates Atmos CLI configuration documents (`atmos.yaml`, files under
> `atmos.d/` or `.atmos.d/`, and project profile fragments) against the same generated JSON Schema that
> `atmos validate schema` uses, so fragments are not skipped. Other YAML files, such as stack manifests, get YAML
> syntax checks plus Atmos structure checks, for example that `import` is a list and `vars` is a map, not a stack
> JSON Schema.

---

### Question 14
<!-- objective: 1.2 -->

A team wants `atmos ai ask` to run in a GitHub Actions job with the `github` provider (GitHub Models) on GitHub.com,
without creating or rotating any secret. What do they configure?

- a) A personal access token with `models: read`, stored as a repository secret and passed to the job
- **b) `models: read`, `${{ github.token }}` passed as `GITHUB_TOKEN`, and `api_key: !env GITHUB_TOKEN`** <-
- c) `contents: write`, `${{ github.token }}` passed as `GITHUB_TOKEN`, and `api_key: !env GITHUB_TOKEN`
- d) `models: read` and the job token, plus a `base_url`, since the provider has no default endpoint

> **Explanation:** In GitHub Actions the built-in token authenticates to GitHub Models when the job grants the
> `models: read` permission, so passing `${{ github.token }}` as `GITHUB_TOKEN` and reading it with
> `api_key: !env GITHUB_TOKEN` needs no extra secret. A personal access token is a secret to create and rotate, and
> `contents: write` is not the permission GitHub Models needs. The provider defaults to the GitHub Models
> endpoint; `base_url` is overridden only for GitHub Enterprise.

---

### Question 15
<!-- objective: 3.2 -->

During `atmos ai chat`, a confirmation prompt appears before the AI runs `write_stack_file`. Which statement about
this prompt is correct?

- **a) Allow once is the default, and the Always choices are saved in `.atmos/ai.settings.local.json`** <-
- b) Always allow is the default, so pressing Enter saves a lasting approval for the tool
- c) Always allow appends the tool to the `ai.tools.allowed` list in the project's `atmos.yaml`
- d) The Always choices last until the chat session ends, and a new session prompts again

> **Explanation:** The prompt offers Allow once (the default, so Enter never saves a decision), Always allow, Deny
> once and Always deny. The two Always choices are saved to `.atmos/ai.settings.local.json`, a user-specific file
> that is gitignored by default, not to `ai.tools.allowed` in `atmos.yaml`, and they persist across sessions until
> that file is deleted.

---

## Answer Key

| # | Answer | # | Answer | # | Answer |
|---|--------|---|--------|---|--------|
| 1 | a      | 2 | d      | 3 | b      |
| 4 | a      | 5 | c      | 6 | c      |
| 7 | a      | 8 | a,c    | 9 | d      |
| 10 | a,b,c | 11 | c     | 12 | d     |
| 13 | b     | 14 | b     | 15 | a     |

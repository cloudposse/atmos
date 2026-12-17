# Fix: AI tool permissions, MCP server policy, context consent, SAML role selection and backend defaults

**Date:** 2026-12-13

## Summary

Several AI, MCP and provisioning paths did less than their documentation promised:

- Read-only AI tools skipped the permission checker, so `ai.tools.blocked` and
  `ai.tools.restricted` had no effect on them.
- `atmos mcp start` ran every tool without any permission check, ignoring `ai.tools.blocked`.
- Tool output and the stack context sent to AI providers were not masked.
- `ai.send_context` / `ai.prompt_on_send` were partly ignored: context was sent based on a keyword
  heuristic, and `ATMOS_AI_SEND_CONTEXT` was not bound.
- Skill `allowed_tools` / `restricted_tools` were not enforced in chat.
- The Codex CLI provider passed the sandbox-bypass flag whenever MCP servers were configured, even without
  `full_auto`.
- A SAML `assume_role` that did not match any role in the assertion silently fell back to the first role.
- `backend create` / `backend update` overwrote the encryption of an existing S3 bucket and replaced its tags.

All of these now behave as documented.

## Context

- AI tools are executed through `pkg/ai/tools/executor.go`; the checker in `pkg/ai/tools/permission/` was
  only consulted for tools that declared `RequiresPermission() == true`, so blocked read-only tools ran.
- The MCP server built its own executor without a checker and had no non-interactive prompter, so there was
  no way to deny a restricted tool over stdio/HTTP.
- `GatherStackContext` and `--ai` analysis prompts embedded raw stack config and command output.
- SAML role selection matched by substring and returned the first role when nothing matched.
- The S3 backend provisioner always applied its default encryption and tags, also to buckets it did not create.

## Changes

- Tool permissions (`pkg/ai/tools/permission/`, `pkg/ai/tools/executor.go`, `pkg/ai/tools/scope.go`):
  - The checker runs for every tool. Order: `yolo` mode, blocked tools, mode, allowed tools, restricted tools,
    then the tool's own `RequiresPermission()`.
  - New non-interactive prompter denies tools that need confirmation, with a hint naming the setting to change.
  - Tool output is masked before it is returned to the model or the MCP client.
  - Skill `allowed_tools` / `restricted_tools` scope the tools offered in chat (`pkg/ai/tui/chat_ai.go`).
    Each turn binds the scope of the skill active when it started (`toolTurn`), so a session or skill switch
    that lands mid-turn cannot change the tools the turn offers or runs. The lists cover tools the chat
    executor runs; CLI providers (Claude Code, Codex CLI) call MCP tools through their own client, which the
    provider's approval policy and the MCP server's global `ai.tools` policy check, not the skill. The docs
    state this limit.
- MCP server (`cmd/mcp/server/start.go`, `pkg/mcp/adapter.go`):
  - Uses the shared checker in non-interactive mode. An unset `ai.tools.mode` means allow, but blocked tools
    are always refused and restricted tools are denied with a hint. `mode: yolo` restores the previous
    unrestricted behavior. An invalid mode makes `atmos mcp start` fail.
  - Denials are returned as MCP error results with hint lines.
- `atmos aws security analyze --ai` registers only read-only tools (`cmd/aws/security/ai_tools.go`,
  `pkg/ai/tools/atmos/setup.go`). Tools that reach the network (vendor, version, and AWS Security Hub finding
  tools), start authentication (`atmos_auth_whoami`), or evaluate YAML functions across all stacks
  (`atmos_describe_dependents`) are also left out, as are tools that evaluate YAML functions (`get_template_context`, `describe_affected`,
  `atmos_secret_list`) or can fetch remote JSON schemas (`atmos_validate_file`, `atmos_validate_schema`, and `atmos_validate_stacks` when `schemas.atmos.manifest` is a URL). `atmos_validate_component` is left out because it evaluates stack YAML functions such as `!exec` with no skip list. The retained stack readers (`atmos_describe_component`, `atmos_list_stacks`, `atmos_list_components`, `atmos_list_values`) load the local stack files and the import cache without evaluating templates or YAML functions in stack values. Loading still renders Go templates in import paths when `templates.settings.enabled` is true, as every stack load does. On a cold cache they can fetch remote stack imports that the repository's own stack configuration declares, and `atmos_toolchain_list` can download the metadata of configured remote toolchain registries (such as a `type: mise` archive) and the Aqua registry index (from the upstream registry, or `ATMOS_TOOLCHAIN_AQUA_REGISTRY_URL` when set) when a configured tool name is not in the built-in catalog or a configured registry. A nested remote import with no TTL is refreshed once per run. Finding text cannot choose what they fetch. This is documented rather than blocked. The read-only tool list applies to tools Atmos runs (API providers); CLI providers such as Claude Code and Codex CLI run a separate tool loop, and the docs say so.
- Context and consent (`pkg/ai/context.go`, `cmd/ai/ask.go`, `pkg/ai/analyze/`, `pkg/config/load.go`):
  - Stack context and `--ai` analysis prompts are masked (Gitleaks patterns plus the existing redaction).
    Fixed a redaction replacement that dropped the key name. Unquoted multi-word values, HCL heredoc bodies, and
    private keys without an algorithm prefix are masked too, as are suffixed secret keys
    (`db_password_value`), block scalar headers with a trailing comment, and CRLF line endings.
    The whole collection under a secret key is masked (YAML lists and mappings, multiline or inline JSON
    arrays and objects), and JSON `null`, number, and boolean secret values no longer swallow the sibling
    fields on the same line. Brackets inside double- or single-quoted items (with `\"` and `''` escapes)
    do not end the masked collection early. The JSON boundary applies only to JSON members (a double-quoted
    key followed by `:`) inside a flow collection (a JSON document or a YAML `{...}`/`[...]`), so YAML
    block values such as `123}tail` or `"password": 123, "tail"` are masked whole. Text inside a quoted
    value that looks like a collection key (for example a password containing `token: [`) is not treated
    as a key, also when the quoted value spans several lines, so the whole value stays masked. A YAML tag
    or anchor before a secret value (such as `!!str`) is masked with it, also when the tag ends the key's
    line and the quoted value starts on the next, and a tag or anchor before a collection (such as
    `!!seq [`) still masks the whole collection without carrying the tag into the masked key. Quotes inside
    a YAML block scalar body (after `|` or `>`) are part of that body and cannot pair with quotes outside
    it, and key-like text in that body (such as an example `api_keys: [`) is not a key. A tag or anchor
    before a block scalar indicator (such as `password: !!str |`) still masks the whole body. A comma or
    bracket in a block plain scalar (such as `see, {docs`) does not open a flow collection, and a bracket in
    a `#` comment inside a secret collection does not end it. Key-like text in a comment is not a key. A
    `-` or `?` is an indicator only at the start of a line and before a blank, so a quote after `see - `
    in a plain scalar does not open a quoted value. A quoted value such as `- "token: [x"` is not read as
    a key. A secret key with no value (`password:`) does not mask the sibling key on the next line; an
    indented value below it is still masked, and so are the continuation lines of a multiline plain
    scalar. A standalone comment does not end a secret block collection. In a YAML flow mapping
    (`{password: x, region: y}`) a plain secret value is masked up to the next `,` or closing bracket, so
    the sibling fields are kept. A key-like line inside a multiline quoted value is part of the value, so it
    cannot split the quoted secret. A quote or bracket inside an HCL heredoc body cannot pair with one after
    it, but key-like text in the body is still masked. A heredoc is recognized only where HCL allows one
    (after `=`, or as a value inside braces or brackets), so a YAML plain scalar such as `note: <<EOT` cannot
    hide the keys after it. The scan measures each quoted value, each run of non-blank characters,
    and each tag or anchor chain once, so masking stays linear in the input size.
    These rules come from a
    lightweight scan of quotes, comments, and brackets, not a full YAML parser. Each discovered context
    file is redacted on its own, so an unclosed quote or bracket in one file cannot change how the next
    file is read.
  - `atmos ai ask` sends stack context only when `ai.send_context` is true. With `ai.prompt_on_send`, the user
    is asked first, and without a TTY nothing is sent and a warning is shown. With `ai.prompt_on_send` false,
    context is sent without a TTY check. The keyword heuristic is removed. `atmos ai exec --context` is an
    explicit request for stack context: it includes the masked context without checking either setting.
  - `ATMOS_AI_SEND_CONTEXT` is bound. Before binding, `pkg/config/ai_send_context_env.go` normalizes the value:
    boolean values plus `yes`/`no` and `on`/`off` (any case) are accepted, and any other value means off, as the
    previous AI-only check did. A shell that still exports `yes` cannot make configuration loading fail for
    non-AI commands. The value is applied after profiles are loaded, so it also overrides a profile (with or
    without imports), and a value declared in the config's `env:` section applies like a real variable.
- Codex CLI provider (`pkg/ai/agent/codexcli/client.go`): the sandbox bypass is used only with `full_auto`;
  otherwise MCP tools run with Codex's own approval policy and an info hint explains how to opt in.
- SAML (`pkg/auth/providers/aws/saml.go`): `assume_role` must match a role ARN in the assertion exactly
  (case- and whitespace-insensitive). A mismatch returns `ErrSAMLRoleNotInAssertion` with the available roles.
  The first role is used only when no `assume_role` is set.
- S3 backend provisioning (`pkg/provisioner/backend/s3.go`, new `s3_defaults.go`): an existing bucket keeps
  its encryption configuration and its tags are merged with the Atmos defaults. This needs
  `s3:GetEncryptionConfiguration` and `s3:GetBucketTagging`. New errors `ErrReadBucketEncryption`,
  `ErrReadBucketTags`. When the 50-tag S3 limit leaves no room for `Name` or `ManagedBy`, the provisioning
  result carries a warning naming the skipped tags. `PutBucketTagging` replaces the whole tag set and has no
  conditional write, so the tags are read immediately before the write and written only when a standard tag is
  missing or different; a concurrent tag edit in that window can still be overwritten (documented).
  After versioning, the public access block and the default encryption are both attempted even when one fails,
  and their errors are joined, so neither depends on the other; a role that cannot read the encryption
  configuration still leaves public access blocked before the provisioning stops. Tags follow only when both
  succeed. A fresh create needs neither read, so the docs say to grant both reads and run
  `atmos terraform backend update` to repair an interrupted bucket.
- Schema descriptions (`pkg/schema/ai.go`, `pkg/datafetcher/schema/atmos/config/1.0.json`) and docs for AI
  configuration, tools, skills, MCP server, providers, environment variables, global flags, auth providers,
  backend provisioning and the CloudFormation backend commands.

## Validation

- `go build ./...`, `go vet` on the changed packages and `gofumpt -l` on the changed files: clean.
- `go test` on `./pkg/ai/... ./pkg/mcp/... ./cmd/mcp/... ./cmd/ai/... ./cmd/aws/... ./pkg/aws/security/...
  ./pkg/auth/... ./pkg/provisioner/backend/... ./pkg/config/... ./pkg/component/aws/cloudformation/...
  ./errors/... ./pkg/datafetcher/... ./pkg/schema/...`: all passed.
- New and updated tests cover the checker order, blocked read-only tools, the non-interactive prompter, output
  masking, skill scoping, MCP mode handling and error results, context masking and consent (TTY, no TTY,
  env var), the Codex bypass, exact SAML role matching, and encryption/tag preservation for existing buckets.
- `golangci-lint` could not be run locally; CI runs it.
- Website build: `cd website && npm run build`.

## Follow-ups

None.

<!-- editorconfig-checker-disable-file -->
# Atmos AI Local Providers — Use Claude Code, Gemini CLI, and OpenAI Codex Instead of API Tokens

**Status:** Phase 1-3 Shipped (all 4 providers), Phase 4 auto-detection Shipped
**Version:** 1.7
**Last Updated:** 2026-07-11

---

## Executive Summary

Atmos AI currently requires users to purchase API tokens from providers (Anthropic, OpenAI,
Google, etc.) to use AI features like `atmos ai chat` or `--ai` flag analysis. Many users
already have Claude Code or Gemini CLI installed with active subscriptions (Claude Max at
$100-200/mo, or Gemini's free tier with Google account).

This PRD proposes adding **local CLI providers** that invoke the user's installed `claude`
or `gemini` binary as a subprocess, reusing their existing subscription instead of requiring
separate API tokens.

**Key Finding:** Claude Code (`claude -p`), Gemini CLI (`gemini -p`) and OpenAI Codex support
non-interactive mode with structured JSON output, making subprocess integration
straightforward. No new protocols or SDKs needed — just `exec.Command` + JSON parsing.

### Why This Matters

1. **No API tokens to buy** — Users with Claude Max or Google accounts use their existing
    subscription. Zero additional cost.
2. **Familiar auth** — Users already authenticated with `claude` or `gemini` on their
    system. No API key configuration in `atmos.yaml`.
3. **Latest models** — CLI tools auto-update. Users always get the latest models without
    Atmos needing to update provider code.
4. **Free tier** — Gemini CLI offers 1,000 requests/day free with just a Google account.
5. **Simplicity** — New users can `brew install --cask claude-code` + `atmos ai chat` with zero
    configuration. The current flow requires: create API account → generate key →
    configure `atmos.yaml` → set env var.

---

## Feasibility Analysis

### Claude Code CLI (`claude -p`)

**Feasibility: YES — HIGH**

Claude Code supports a non-interactive print mode that accepts a prompt and returns
structured output:

```bash
# Basic usage.
claude -p "Explain this terraform plan"

# Structured JSON output.
claude -p "Analyze this" --output-format json

# Schema-validated output.
claude -p "List issues" --json-schema '{"type":"object","properties":{"issues":{"type":"array"}}}'

# Pipe context via stdin.
cat plan.txt | claude -p "Analyze this terraform plan"

# Control tool access and budget.
claude -p "query" --max-turns 3 --max-budget-usd 0.50 --allowedTools "Read,Glob,Grep"

# Custom system prompt.
claude -p "query" --append-system-prompt "You are an Atmos infrastructure expert"

# Load MCP servers (Atmos can provide its own MCP config).
claude -p "query" --mcp-config ./atmos-mcp.json

# Continue a conversation.
claude -p "follow up" --resume <session-id>
```

**Output format (`--output-format json`):**
```json
{
  "type": "result",
  "subtype": "success",
  "cost_usd": 0.003,
  "duration_ms": 1250,
  "duration_api_ms": 980,
  "is_error": false,
  "num_turns": 1,
  "result": "The terraform plan shows 3 resources will be created...",
  "session_id": "abc123",
  "total_cost_usd": 0.003
}
```

**Authentication:** Uses the user's Claude Code OAuth session (Claude Pro/Max subscription).
No API key needed. The user authenticates once with `claude auth login`.

**Pricing:** Included in Claude Pro ($20/mo) or Claude Max ($100-200/mo) subscription.
No per-token charges.

### Gemini CLI (`gemini -p`)

**Feasibility: YES — HIGH**

Gemini CLI supports non-interactive mode:

```bash
# Basic usage.
gemini -p "Explain this infrastructure"

# JSON output.
gemini -p "Analyze" --output-format json

# Streaming JSON events.
gemini -p "query" --output-format stream-json

# Model selection.
gemini -p "query" -m gemini-2.5-flash

# Include directory context.
gemini -p "Review this component" --include-directories ../components
```

**Authentication:** Google Sign-In (OAuth) via browser. No API key required for free tier.

**Pricing:**
- Free tier: 60 requests/min, 1,000 requests/day (with Google account)
- Paid tier: Higher rate limits with AI Studio API key

### OpenAI Codex CLI (`codex exec`)

**Feasibility: YES — HIGH**

OpenAI Codex CLI is a full-featured coding agent comparable to Claude Code. It supports
non-interactive execution via the `codex exec` subcommand:

```bash
# Basic non-interactive usage.
codex exec "Explain this terraform plan"

# Structured JSONL output (streaming events).
codex exec --json "Analyze this infrastructure"

# JSON Schema validated output.
codex exec --output-schema ./response-schema.json "List issues"

# Pipe context via stdin.
cat plan.txt | codex exec -

# Full-auto mode (no approval prompts).
codex exec --full-auto "Fix the linting errors"

# Save final response to file.
codex exec -o result.txt "Summarize the changes"

# Select model.
codex exec -m gpt-5.4-mini "Quick analysis"

# Resume a previous session.
codex exec resume --last

# Load MCP servers.
# Configured via ~/.codex/config.toml [mcp_servers.<name>] section.
```

**Output format (`--json`):**

Codex CLI emits JSONL (newline-delimited JSON) events:
```json
{"type":"thread.started","thread_id":"019d499a-ca7f-7ec3-af21-5860784b0a11"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Analysis..."}}
{"type":"turn.completed","usage":{"input_tokens":1200,"output_tokens":450}}
```

**Note:** The actual Codex CLI output uses `item.type="agent_message"` with text directly
on `item.text`, not `item.type="message"` with nested `item.content[].text` as documented
in the OpenAI API reference. The Atmos parser handles both formats for compatibility.

**Authentication — dual model:**
- **ChatGPT subscription** (default): `codex login` — usage counts against plan limits
  - Plus ($20/mo): 30-150 messages per 5 hours
  - Pro ($200/mo): 300-1,500 messages per 5 hours
  - Team/Business/Enterprise: included
- **API key**: `CODEX_API_KEY` env var — billed per token

**MCP support:** Full MCP client AND server. Can load MCP servers from config and also
act as an MCP server itself (`codex mcp-server`).

**Installation:**
- npm: `npm install -g @openai/codex`
- Homebrew: `brew install --cask codex`
- Binary: GitHub Releases (macOS/Linux ARM/x86)

**Models:** gpt-5.4 (default), gpt-5.4-mini, gpt-5.3-codex, local models via `--oss` (Ollama).

**Unique features vs Claude Code/Gemini CLI:**
- `--output-schema` for JSON Schema validated output
- `codex cloud exec` for remote/cloud execution
- `--oss` flag for local Ollama models (no cloud needed)
- TypeScript SDK (`@openai/codex-sdk`) for programmatic embedding
- Open source (Apache 2.0)
- Can act as MCP server (`codex mcp-server`)

### Summary of All Local AI Tools

| Tool               | Non-Interactive Mode | Structured Output | MCP             | Subscription Auth | Free Tier    | Feasibility    |
|--------------------|----------------------|-------------------|-----------------|-------------------|--------------|----------------|
| Claude Code        | `claude -p`          | JSON              | Client only     | Claude Pro/Max    | No           | **YES — HIGH** |
| Codex CLI          | `codex exec`         | JSONL + Schema    | Client + Server | ChatGPT Plus/Pro  | No           | **YES — HIGH** |
| Gemini CLI         | `gemini -p`          | JSON              | Client ⚠️       | Google account    | Yes (1K/day) | **YES — HIGH** |
| GitHub Copilot CLI | Retired              | N/A               | N/A             | N/A               | N/A          | NO             |
| Cursor CLI         | No programmatic API  | N/A               | N/A             | N/A               | N/A          | NO             |

### Claude Agent SDK / Codex SDK — Why NOT to Use Them

Both Claude Agent SDK (Python/TypeScript) and Codex SDK (TypeScript) exist but are
**not suitable** for direct Atmos integration:

1. **Language mismatch** — Both SDKs are Python/TypeScript, Atmos is Go. Would require
    bundling a runtime.
2. **Licensing restriction (Claude)** — Anthropic explicitly states: "Unless previously
    approved, Anthropic does not allow third party developers to offer claude.ai login or
    rate limits for their products."
3. **Unnecessary** — The CLI tools (`claude -p`, `codex exec`, `gemini -p`) provide
    everything the SDKs do, with simpler integration (subprocess vs. FFI).

**Important distinction:** When Atmos invokes the user's locally installed CLI binary,
the user is running their own tool — Atmos is not "offering" any provider's login. This is
the same pattern as Atmos invoking `terraform` — it uses the user's installation, not a
bundled copy.

---

## Architecture

### Provider Registration

Three new providers join the existing 7-provider registry:

```text
pkg/ai/agent/
├── anthropic/       # (existing) Direct Anthropic API
├── openai/          # (existing) Direct OpenAI API
├── gemini/          # (existing) Direct Google AI API
├── grok/            # (existing) Direct xAI API
├── ollama/          # (existing) Local Ollama API
├── bedrock/         # (existing) AWS Bedrock API
├── azureopenai/     # (existing) Azure OpenAI API
├── claudecode/      # (NEW) Claude Code CLI subprocess
├── codexcli/        # (NEW) OpenAI Codex CLI subprocess
└── geminicli/       # (NEW) Gemini CLI subprocess
```

Each new provider implements the existing `registry.Client` interface by shelling out to
the CLI binary and parsing JSON/JSONL responses.

**Interface note:** The `registry.Client` interface has 5 methods (`SendMessage`,
`SendMessageWithTools`, `SendMessageWithHistory`, `SendMessageWithToolsAndHistory`,
`SendMessageWithSystemPromptAndTools`). CLI providers implement `SendMessage` natively.
Tool-use methods (`SendMessageWithTools`, etc.) are not supported because the CLI subprocess
manages its own tool loop internally. These methods return a "not supported" error — the
executor falls back to `SendMessage` with tool descriptions included in the prompt text.
For tool execution, MCP pass-through (Phase 3) is the recommended approach.

### Execution Flow — CLI Provider with MCP Pass-Through

This diagram shows the complete flow when a CLI provider (e.g., `claude-code`) is used
with MCP servers configured in `atmos.yaml`. This is the most complex path — simple
prompt-only queries skip steps 3-8.

```text
┌─────────────────────────────────────────────────────────────────────┐
│  1. User runs: atmos ai ask "What did we spend on EC2 last month?"  │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  2. Atmos reads atmos.yaml                                          │
│     • AI provider: claude-code (CLI provider)                       │
│     • MCP servers: 2 configured (aws-docs, aws-billing)             │
│     • Auth identity: "readonly" on servers that need credentials    │
│     • Toolchain: uv → astral-sh/uv (for uvx binary)                 │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  3. Atmos resolves toolchain                                        │
│     • Loads toolchain dependencies (uv → astral-sh/uv)              │
│     • Extracts toolchain bin PATH: ~/.atmos/toolchain/bin/...       │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  4. Atmos generates MCP config                                      │
│     (CLI providers skip MCP routing — ALL servers are included)     │
│                                                                     │
│     For each MCP server in atmos.yaml:                              │
│     • Servers WITH identity → wrapped with atmos auth exec:         │
│       command: "atmos"                                              │
│       args: ["auth", "exec", "-i", "readonly", "--",                │
│              "uvx", "awslabs.billing-cost-management-mcp-server"]   │
│     • Servers WITHOUT identity → command used directly              │
│     • Toolchain PATH injected into each server's env                │
│     • Env var keys uppercased (Viper lowercases YAML keys)          │
│     • ATMOS_* env vars injected (Codex CLI only)                    │
│                                                                     │
│     Config delivery per provider:                                   │
│     • Claude Code: temp .mcp.json via --mcp-config flag             │
│     • Codex CLI: ~/.codex/config.toml (backup/restore after exit)   │
│     • Gemini CLI: .gemini/settings.json in cwd (backup/restore)     │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  5. Atmos invokes the CLI tool as a subprocess                      │
│                                                                     │
│     Claude Code:                                                    │
│       claude -p --output-format json --max-turns 10 \               │
│         --mcp-config /tmp/atmos-mcp.json \                          │
│         --dangerously-skip-permissions                              │
│                                                                     │
│     Codex CLI:                                                      │
│       codex exec --json \                                           │
│         --dangerously-bypass-approvals-and-sandbox                  │
│                                                                     │
│     Prompt sent via stdin.                                          │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  6. CLI tool reads the MCP config and starts relevant servers       │
│                                                                     │
│     The CLI tool sees all configured servers and their tools.       │
│     It decides which server to use based on the query.              │
│     → Starts aws-billing MCP server from the config:                │
│       atmos auth exec -i readonly -- \                              │
│         uvx awslabs.billing-cost-management-mcp-server@latest       │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  7. atmos auth exec handles authentication                          │
│                                                                     │
│     • Resolves "readonly" identity through SSO provider chain       │
│     • Writes credentials to ~/.aws/atmos/<realm>/                   │
│     • Sets AWS_SHARED_CREDENTIALS_FILE, AWS_CONFIG_FILE,            │
│       AWS_PROFILE on the subprocess environment                     │
│     • Starts the MCP server with authenticated credentials          │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  8. MCP server runs with AWS credentials                            │
│                                                                     │
│     • uvx installs awslabs.billing-cost-management-mcp-server       │
│     • MCP server connects to AWS Cost Explorer API                  │
│     • CLI tool calls the billing tool via JSON-RPC                  │
│     • Tool returns raw cost data (service line items, amounts)      │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  9. CLI tool analyzes the raw data and returns result               │
│                                                                     │
│     Claude Code JSON:                                               │
│       { "type": "result", "result": "EC2 spend was $88.10." }       │
│                                                                     │
│     Codex CLI JSONL:                                                │
│       {"type":"item.completed","item":{"type":"agent_message",      │
│        "text":"EC2 spend was $88.10."}}                             │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  10. Atmos parses the response and renders it                       │
│                                                                     │
│      EC2 spend was $88.10.                                          │
│                                                                     │
│  11. Atmos cleans up (temp MCP config, restore backed-up config)    │
└─────────────────────────────────────────────────────────────────────┘
```

### Execution Flow — API Provider with MCP Routing

For comparison, here's the flow when an API provider (e.g., `anthropic`) is used with
MCP servers. The key difference is that Atmos manages MCP servers directly and routes
to the relevant ones based on the query.

```text
┌─────────────────────────────────────────────────────────────────────┐
│  1. User runs: atmos ai ask "What did we spend on EC2 last month?"  │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  2. Atmos reads atmos.yaml                                          │
│     • AI provider: anthropic (API provider)                         │
│     • MCP servers: 2 configured (aws-docs, aws-billing)             │
│     • API key: from ANTHROPIC_API_KEY env var                       │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  3. Smart MCP routing                                               │
│     • Atmos sends server descriptions + query to the AI provider    │
│     • AI returns: ["aws-billing"] (relevant to "EC2 spend")         │
│     • Only aws-billing is started (aws-docs skipped)                │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  4. Atmos starts the MCP server with auth credentials               │
│     • atmos auth exec -i readonly -- uvx awslabs.billing@latest     │
│     • MCP server connects, tools are registered in Atmos            │
│     • Tools appear alongside native Atmos tools (describe, list)    │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  5. Atmos sends prompt + tool definitions to the API                │
│     • API call to Anthropic with tool schemas                       │
│     • AI decides to call the billing tool                           │
│     • Atmos executes the tool and returns results to the AI         │
│     • AI generates final response from the tool results             │
└─────────────────────────────┬───────────────────────────────────────┘
                              ▼
┌─────────────────────────────────────────────────────────────────────┐
│  6. Atmos displays the result with markdown rendering               │
│                                                                     │
│      EC2 spend was $88.10.                                          │
│                                                                     │
│  7. Atmos stops MCP server(s)                                       │
└─────────────────────────────────────────────────────────────────────┘
```

**Key difference:** With API providers, Atmos manages the tool execution loop — it sends
tool definitions, executes tools on behalf of the AI, and returns results. With CLI
providers, the CLI tool manages its own tool loop — Atmos just provides the MCP config
and the CLI tool handles everything internally.

### Configuration

**Zero-config mode** (auto-detect installed CLI):

```yaml
# atmos.yaml
ai:
  enabled: true
  default_provider: claude-code
  # No api_key, no model needed.
  # Atmos auto-detects the installed claude binary and uses
  # the user's subscription.
```

**Explicit configuration** (follows existing `ai.providers.<name>` pattern):

```yaml
ai:
  enabled: true
  default_provider: claude-code
  providers:
    claude-code:
      # Path to claude binary (optional, defaults to exec.LookPath).
      binary: /usr/local/bin/claude
      # Max agentic turns per invocation.
      max_turns: 5
      # Budget cap per invocation (USD).
      max_budget_usd: 1.00
      # Allowed tools for Claude Code to use.
      allowed_tools:
        - Read
        - Glob
        - Grep

    codex-cli:
      # Path to codex binary (optional, defaults to exec.LookPath).
      binary: /usr/local/bin/codex
      # Model selection.
      model: gpt-5.4-mini
      # Approval policy: full-auto for file writes (no MCP).
      # With full_auto and MCP servers configured, --dangerously-bypass-approvals-and-sandbox
      # is used (full-auto doesn't approve MCP tool calls). Without full_auto, neither flag is passed.
      full_auto: true

    gemini-cli:
      binary: /usr/local/bin/gemini
      model: gemini-2.5-flash
```

**Note:** CLI providers use the same `ai.providers.<name>` structure as API providers.
Fields like `api_key` are simply not needed — the CLI handles auth via its own session.
CLI-specific fields (`binary`, `max_turns`, `max_budget_usd`, `full_auto`, `allowed_tools`)
are stored as extended provider config.

### Provider Implementations

#### Claude Code Provider

```go
// pkg/ai/agent/claudecode/client.go

type Client struct {
    binaryPath string
    maxTurns   int
    maxBudget  float64
    tools      []string
    fallback   string
}

func (c *Client) SendMessage(ctx context.Context, prompt string) (string, error) {
    args := []string{
        "-p",
        "--output-format", "json",
        "--max-turns", strconv.Itoa(c.maxTurns),
    }
    if c.maxBudget > 0 {
        args = append(args, "--max-budget-usd", fmt.Sprintf("%.2f", c.maxBudget))
    }
    if c.fallback != "" {
        args = append(args, "--fallback-model", c.fallback)
    }

    cmd := exec.CommandContext(ctx, c.binaryPath, args...)
    cmd.Stdin = strings.NewReader(prompt)

    output, err := cmd.Output()
    if err != nil {
        return "", fmt.Errorf("claude-code execution failed: %w", err)
    }

    var response claudeCodeResponse
    if err := json.Unmarshal(output, &response); err != nil {
        return "", fmt.Errorf("failed to parse claude-code response: %w", err)
    }

    if response.IsError {
        return "", fmt.Errorf("claude-code error: %s", response.Result)
    }

    return response.Result, nil
}

type claudeCodeResponse struct {
    Type         string  `json:"type"`
    Result       string  `json:"result"`
    CostUSD      float64 `json:"cost_usd"`
    TotalCostUSD float64 `json:"total_cost_usd"`
    DurationMS   int     `json:"duration_ms"`
    IsError      bool    `json:"is_error"`
    SessionID    string  `json:"session_id"`
    NumTurns     int     `json:"num_turns"`
}
```

#### OpenAI Codex CLI Provider

```go
// pkg/ai/agent/codexcli/client.go

type Client struct {
    binaryPath     string
    model          string
    fullAuto       bool
    mcpServers     map[string]schema.MCPServerConfig
    toolchainPATH  string
    hasMCPServers  bool   // True if MCP servers were written to ~/.codex/config.toml.
    originalConfig []byte // Original ~/.codex/config.toml content for restore.
    configBackedUp bool
}

func (c *Client) SendMessage(ctx context.Context, prompt string) (string, error) {
    args := []string{"exec", "--json"}
    if c.model != "" && c.model != ProviderName {
        args = append(args, "-m", c.model)
    }
    // --full-auto only auto-approves file writes, not MCP tool calls.
    // --dangerously-bypass-approvals-and-sandbox is needed for unattended MCP calls,
    // so it is passed only when the user opted in with full_auto.
    if c.fullAuto && c.hasMCPServers {
        args = append(args, "--dangerously-bypass-approvals-and-sandbox")
    } else if c.fullAuto {
        args = append(args, "--full-auto")
    }

    cmd := exec.CommandContext(ctx, c.binaryPath, args...)
    cmd.Stdin = strings.NewReader(prompt)

    // Restore ~/.codex/config.toml after Codex exits.
    if c.hasMCPServers {
        defer c.restoreGlobalConfig()
    }

    var stdout, stderr bytes.Buffer
    cmd.Stdout = &stdout
    cmd.Stderr = &stderr

    if err := cmd.Run(); err != nil { ... }

    return ExtractResult(stdout.Bytes())
}

// ExtractResult parses JSONL and extracts text from "agent_message" or "message" events.
func ExtractResult(output []byte) (string, error) {
    var lastText string
    scanner := bufio.NewScanner(bytes.NewReader(output))
    for scanner.Scan() {
        if text := extractTextFromEvent(scanner.Bytes()); text != "" {
            lastText = text
        }
    }
    if lastText == "" {
        trimmed := strings.TrimSpace(string(output))
        if trimmed != "" { return trimmed, nil }
        return "", errUtils.ErrCLIProviderParseResponse
    }
    return lastText, nil
}
```

#### Gemini CLI Provider

```go
// pkg/ai/agent/geminicli/client.go

type Client struct {
    binaryPath string
    model      string
    includeDirs bool
}

func (c *Client) SendMessage(ctx context.Context, prompt string) (string, error) {
    args := []string{
        "-p",
        "--output-format", "json",
    }
    if c.model != "" {
        args = append(args, "-m", c.model)
    }

    cmd := exec.CommandContext(ctx, c.binaryPath, args...)
    cmd.Stdin = strings.NewReader(prompt)

    output, err := cmd.Output()
    if err != nil {
        return "", fmt.Errorf("gemini-cli execution failed: %w", err)
    }

    var response geminiCLIResponse
    if err := json.Unmarshal(output, &response); err != nil {
        // Gemini CLI may return plain text in some modes.
        return string(output), nil
    }

    return response.Response, nil
}

type geminiResponse struct {
    SessionID string `json:"session_id"`
    Response  string `json:"response"` // Note: "response" not "result".
}
```

**Gemini CLI output format (`--output-format json`):**

Gemini CLI returns structured JSON with the model response. When `--output-format stream-json`
is used, it emits newline-delimited JSON events for incremental processing.

**Gemini CLI key differences from Claude Code:**

| Feature               | Claude Code (`claude -p`)            | Gemini CLI (`gemini -p`)             |
|-----------------------|--------------------------------------|--------------------------------------|
| **Auth**              | OAuth (Claude Pro/Max)               | Google Sign-In (free tier available) |
| **Cost**              | $20-200/mo subscription              | Free (1K req/day) or API key         |
| **Structured output** | `--json-schema` for validated output | `--output-format json`               |
| **Tool control**      | `--allowedTools` flag                | N/A                                  |
| **Budget cap**        | `--max-budget-usd`                   | N/A                                  |
| **Session resume**    | `--resume <session-id>`              | N/A                                  |
| **MCP config**        | `--mcp-config file.json`             | `.gemini/settings.json` (blocked ⚠️) |
| **System prompt**     | `--append-system-prompt`             | N/A (via prompt engineering)         |
| **Model selection**   | `--fallback-model`                   | `-m gemini-2.5-flash`                |
| **Directory context** | N/A (uses MCP/tools)                 | `--include-directories`              |
| **Max turns**         | `--max-turns N`                      | N/A                                  |

**When to use which:**

- **Claude Code** — Best for complex infrastructure analysis, tool-use workflows, MCP
  integration, and users with Claude Max subscriptions. Richest feature set.
- **Codex CLI** — Best for OpenAI users with ChatGPT Plus/Pro subscriptions. Full MCP
  support (client + server), JSON Schema output validation, open source, local model
  support via Ollama.
- **Gemini CLI** — Best for cost-conscious users (free tier), quick prompt-only queries,
  and environments where Google auth is already available. MCP servers are not available
  with the free `oauth-personal` tier — use Claude Code or Codex CLI for MCP workflows.

### MCP Integration — Best of Both Worlds

The most powerful usage combines local providers with MCP:

```yaml
ai:
  default_provider: claude-code

mcp:
  servers:
    aws-cost-explorer:
      command: "uvx"
      args: ["awslabs.cost-explorer-mcp-server@latest"]
      identity: "billing-readonly"  # Atmos Auth identity (from the auth section)
```

When the user runs `atmos ai chat`:

1. Atmos starts the AWS Cost Explorer MCP server (with auth credentials).
2. Atmos generates a temporary `mcp.json` config pointing to the running MCP server.
3. Atmos invokes `claude -p --mcp-config /tmp/atmos-mcp.json "query"`.
4. Claude Code can use both its built-in tools AND the Atmos MCP tools AND the AWS MCP
    tools — all through the user's Claude Max subscription.

```text
User's Claude Max subscription
          │
    claude -p --mcp-config atmos-mcp.json
          │
    ┌─────┴───────────────────────────┐
    │         Claude Code              │
    │  ┌──────────┐  ┌──────────────┐ │
    │  │ Built-in │  │ MCP Clients  │ │
    │  │ Tools    │  │              │ │
    │  │ (Read,   │  │ ┌──────────┐ │ │
    │  │  Edit,   │  │ │ Atmos    │ │ │
    │  │  Bash)   │  │ │ MCP Srv  │ │ │
    │  └──────────┘  │ ├──────────┤ │ │
    │                │ │ AWS Cost │ │ │
    │                │ │ Explorer │ │ │
    │                │ └──────────┘ │ │
    │                └──────────────┘ │
    └─────────────────────────────────┘
```

---

## User Experience Comparison

### Current Flow (API Tokens)

```text
1. Sign up for Anthropic Console account
2. Add payment method
3. Generate API key
4. Configure atmos.yaml:
    ai:
      provider: anthropic
      api_key_env_var: ANTHROPIC_API_KEY
5. Set env var: export ANTHROPIC_API_KEY=sk-ant-...
6. Run: atmos ai chat
    → Pay per token ($3-15 per million tokens)
```

### New Flow (Local Provider)

```text
1. Install Claude Code: brew install --cask claude-code  (already done by most users)
2. Authenticate: claude auth login  (already done by most users)
3. Configure atmos.yaml:
    ai:
      provider: claude-code
4. Run: atmos ai chat
    → Uses existing Claude Max subscription
    → No additional cost
```

### Even Simpler — Auto-Detection

```text
# If claude is on PATH and no provider is configured:
ai:
  enabled: true
  # provider auto-detected: claude-code (found /usr/local/bin/claude)
```

---

## Comparison Matrix

| Feature               | API Providers (Current)    | Claude Code             | Codex CLI                | Gemini CLI                    |
|-----------------------|----------------------------|-------------------------|--------------------------|-------------------------------|
| **Setup**             | API account + key + config | `brew install --cask claude-code`   | `npm i -g @openai/codex` | `npm i -g @google/gemini-cli` |
| **Auth**              | API key in env var         | OAuth (subscription)    | OAuth or API key         | Google Sign-In                |
| **Cost**              | Per-token ($3-15/M tokens) | $20-200/mo subscription | $20-200/mo or per-token  | Free (1K/day)                 |
| **Models**            | Configurable               | Latest (auto-updates)   | gpt-5.4, gpt-5.4-mini    | gemini-2.5-flash              |
| **Tool use**          | Atmos tools only           | Claude tools + MCP      | Codex tools + MCP        | Gemini built-in tools only    |
| **MCP**               | N/A                        | Client only             | Client + Server          | Blocked with free tier ⚠️     |
| **Structured output** | Provider-dependent         | JSON + schema           | JSONL + JSON Schema      | JSON                          |
| **Session**           | Atmos-managed SQLite       | Claude-managed          | Codex-managed            | N/A                           |
| **Offline**           | No (except Ollama)         | No                      | Yes (`--oss` Ollama)     | No                            |
| **Rate limits**       | API-specific               | Subscription tier       | Subscription or API      | 60/min, 1K/day (free)         |
| **Open source**       | N/A                        | No                      | Yes (Apache 2.0)         | Yes (Apache 2.0)              |

---

## Tool and MCP Integration — Key Difference from API Providers

With API providers (Anthropic, OpenAI, etc.), Atmos sends tool definitions directly to the
AI provider and manages the tool execution loop in-process. The AI decides which tools to
call, Atmos executes them, and sends results back.

**CLI providers cannot receive tool definitions directly.** The CLI subprocess manages its
own tool loop internally. Atmos has no way to inject custom tool schemas into
`claude -p` or `codex exec`.

**MCP server routing and registration is skipped for CLI providers.** When a CLI provider
is selected (`claude-code`, `codex-cli`, `gemini-cli`), Atmos does NOT:

- Call the AI to select relevant MCP servers (no routing call)
- Start MCP server subprocesses
- Register MCP tools in the Atmos tool registry
- Show "MCP routing selected..." or "MCP server started..." messages

This is enforced by `isCLIProvider()` in `cmd/ai/init.go`. The check uses the
`default_provider` name from `atmos.yaml` to determine if the provider is CLI-based.

Instead, MCP servers are available to CLI providers via **MCP pass-through** (Phase 3) —
Atmos generates a provider-specific MCP config and passes it to the CLI tool. The CLI
tool starts and manages the MCP servers itself, each with their own approach:

- **Claude Code**: Temp `.mcp.json` file passed via `--mcp-config` flag.
- **Codex CLI**: MCP servers written to `~/.codex/config.toml` (backup/restore after exit).
- **Gemini CLI**: `.gemini/settings.json` written to current working directory.

In all cases, MCP servers with `identity` are wrapped with `atmos auth exec -i <identity> --`
for automatic credential injection. Toolchain PATH and `ATMOS_*` env vars are injected
so subprocesses can find `uvx`/`npx` and auth config.

| Capability                                 | API Providers           | CLI Providers (Phase 1-2) | CLI Providers (Phase 3) |
|--------------------------------------------|-------------------------|---------------------------|-------------------------|
| **Atmos tools** (describe, list, validate) | Direct injection        | Not available             | Via MCP pass-through    |
| **External MCP tools** (AWS, custom)       | Via BridgedTool         | Not available             | Via MCP pass-through    |
| **Tool execution loop**                    | Atmos-managed           | N/A                       | CLI-managed             |
| **Tool results in output**                 | Tool Executions section | N/A                       | Displayed by CLI tool   |

Phase 3 MCP pass-through is shipped for Claude Code and Codex CLI. Gemini CLI has the
implementation complete, but MCP is blocked server-side for personal Google accounts (see
Known Limitations). Without MCP pass-through, CLI providers work as **prompt-only** — the
AI answers based on the prompt text and any context Atmos provides.

---

## Phased Implementation

### Phase 1: Claude Code Provider (MVP) ✅ Shipped

- `pkg/ai/agent/claudecode/` with `registry.Client` interface.
- Auto-detect `claude` binary via `exec.LookPath`.
- `claude -p --output-format json` invocation with JSON response parsing.
- Configuration in `atmos.yaml` under `ai.providers.claude-code`.
- Error handling: binary not found, auth expired, rate limited.
- 15 unit tests.

### Phase 2: Codex CLI + Gemini CLI Providers ✅ Shipped

- `pkg/ai/agent/codexcli/` with `registry.Client` interface.
- Auto-detect `codex` binary. `codex exec --json` invocation with JSONL parsing.
- `pkg/ai/agent/geminicli/` with `registry.Client` interface.
- Auto-detect `gemini` binary. `gemini -p --output-format json` invocation.
- Configuration in `atmos.yaml` under `ai.providers.codex-cli` / `gemini-cli`.
- 19 unit tests across both providers.

### Phase 3: MCP Pass-Through ✅ Shipped (Claude Code, Codex CLI)

**Goal:** Give CLI providers access to the same MCP tools that API providers have.

**Key insight:** `atmos mcp export` already generates `.mcp.json` with auth-wrapped
servers. The exported config is exactly what Claude Code needs.

**How it works:**

1. When a CLI provider is selected and `mcp.servers` is configured in `atmos.yaml`:
2. Atmos generates a temp `.mcp.json` via `WriteMCPConfigToTempFile()`.
3. The exported `.mcp.json` wraps each server with `atmos auth exec -i <identity> --`
    for automatic credential injection (same as IDE integration).
4. Env var keys are uppercased (Viper lowercases them, but env vars must be UPPERCASE).
5. Toolchain PATH is injected so `uvx`/`npx` are available to MCP server subprocesses.
6. Atmos passes `--mcp-config <temp-file>` to Claude Code. For `atmos ai ask`, Claude runs over
    the stdio control protocol (see [Interactive Approval and Progress](#interactive-approval-and-progress-claude-code)),
    so permission requests reach the Atmos permission system instead of being auto-approved.
7. Earlier versions also passed `--dangerously-skip-permissions`, because `-p` mode is
    non-interactive and cannot show approval prompts. That flag auto-approved every tool call,
    including Claude's built-in Bash and Edit tools. For `chat`, `ask`, and `exec`, Atmos no longer passes it. Users
    who want unattended runs set `ai.tools.mode: allow` or `yolo`.
8. The temp file is cleaned up after the CLI tool exits.

**Implemented for:**
- ✅ Claude Code: `claude -p --mcp-config <file>` with the stdio control protocol for approvals (previously `--dangerously-skip-permissions`)
- ⚠️ Gemini CLI: writes `.gemini/settings.json` to cwd, passes `--allowed-mcp-server-names` — **MCP blocked with `oauth-personal` auth** (see Known Limitations)
- ✅ Codex CLI: writes to `~/.codex/config.toml` (backup/restore), uses `--dangerously-bypass-approvals-and-sandbox` only with `full_auto: true`

**Gemini CLI approach:**
Gemini CLI has no `--mcp-config` flag. Instead, it reads MCP servers from
`.gemini/settings.json` in the project directory. Atmos writes `.gemini/settings.json`
in the **current working directory** (not a temp dir) because Gemini CLI's Trusted Folders
feature blocks MCP servers in untrusted directories. The `--approval-mode auto_edit` flag
is used instead of `--yolo` because Google Workspace admin policies may block YOLO mode.
Server names are passed via `--allowed-mcp-server-names` to explicitly enable them.

**Gemini CLI — Trusted Folders and admin restrictions:**

Gemini CLI has a security feature called "Trusted Folders" that blocks MCP servers,
YOLO mode, and workspace settings in untrusted directories. Enterprise settings are
controlled at three levels:

1. **System settings** (highest precedence):
    - macOS: `/Library/Application Support/GeminiCli/settings.json`
    - Linux: `/etc/gemini-cli/settings.json`
    - Override via `GEMINI_CLI_SYSTEM_SETTINGS_PATH` env var
    - Can set `security.disableYoloMode: true` and control `mcp.allowed` list

2. **Google Workspace admin policies:**
    When authenticated with a managed Google Workspace account, the admin may enforce:
    - MCP disabled: `"MCP is disabled by your administrator"`
    - YOLO disabled: `"YOLO mode is disabled by secureModeEnabled setting"`
    - These cannot be overridden locally — requires admin action

3. **Folder trust:**
    - Trust is stored in `~/.gemini/trustedFolders.json`
    - Untrusted folders block: MCP servers, workspace settings, tool auto-accept
    - Atmos writes to cwd (trusted by user) instead of temp dirs to avoid this

**Gemini CLI MCP — Known Limitation with `oauth-personal` auth:**

When using `oauth-personal` authentication (the default for personal `@gmail.com` accounts),
Gemini CLI routes all requests through Google's internal proxy project (`splendid-syntax-pf16k`).
**Google has disabled the MCP feature flag on this proxy for all personal accounts.** This is
a server-side restriction that cannot be overridden by any local configuration.

**This restriction is based on account type, not subscription tier.** Even users paying for
Gemini Advanced or Gemini 3 Pro are affected — the paid subscription controls model quality
and rate limits, but the MCP feature gate is an orthogonal infrastructure decision by Google.
All `@gmail.com` accounts route through the same proxy regardless of tier.

**How Gemini CLI authentication works:**

Gemini CLI supports three authentication modes, each with different infrastructure paths:

| Auth Mode        | Account Type                         | MCP Support          | How It Works                                                          |
|------------------|--------------------------------------|----------------------|-----------------------------------------------------------------------|
| `oauth-personal` | Personal `@gmail.com` (free or paid) | **Blocked**          | Routes through Google's internal proxy with MCP feature flag disabled |
| `gemini-api-key` | AI Studio API key (any account)      | **Works**            | Direct API calls to Gemini API, bypasses the proxy entirely           |
| Google Workspace | Managed `@company.com` accounts      | **Admin-controlled** | Routes through org proxy, admin can enable/disable MCP                |

The `oauth-personal` mode is the default when running `gemini auth login` with a personal
Google account. The proxy it uses (`cloudcode-pa.googleapis.com`) handles all personal
account traffic and has MCP disabled at the infrastructure level — there is no user-facing
setting, admin console, or environment variable that can override this.

**Symptoms:**
- `gemini mcp list` returns exit code 52: "MCP is disabled by your administrator"
- The error message says "please request an update to the settings at: https://goo.gle/manage-gemini-cli"
  but that link redirects to `https://geminicli.com/` — a dead end for personal accounts
- Gemini CLI can **read** `.gemini/settings.json` and **see** configured MCP server names,
  but the servers are never loaded as tools (verified: `totalCalls: 0` in response stats)
- No local settings file, environment variable, or admin console can fix this

**What we verified during investigation (2026-04-01):**
- `~/.gemini/settings.json` has `"selectedType": "oauth-personal"` (personal Gmail account)
- No system settings file exists at `/Library/Application Support/GeminiCli/settings.json`
- No `GEMINI_CLI_SYSTEM_SETTINGS_PATH` env var is set
- The working directory IS in `~/.gemini/trustedFolders.json` (Trusted Folders is not the issue)
- `.gemini/settings.json` in cwd has correct `mcpServers` format with all servers
- Gemini CLI version 0.28.2
- `gemini -p "List available MCP tool names"` returns server names (reads settings.json via
  `read_file` tool) but `stats.tools.totalCalls: 0` — no MCP tools were actually invoked
- Adding `"admin": { "mcp": { "enabled": true } }` to user settings has no effect

**Workaround — switch to API key auth:**
1. Get a Gemini API key from [AI Studio](https://aistudio.google.com/app/apikey)
2. Set `selectedType: "gemini-api-key"` in `~/.gemini/settings.json`
3. Set `GEMINI_API_KEY` env var

**However**, using an API key makes `gemini-cli` functionally equivalent to the existing
`gemini` API provider (which Atmos already supports) — it uses the same models and the
same API billing. The key value proposition of `gemini-cli` (free tier with personal
Google account, no API tokens needed) is lost when switching to API key auth.

**Future outlook:** This restriction may be lifted in a future Gemini CLI release as Google
rolls out MCP support more broadly. The implementation on the Atmos side is complete —
`.gemini/settings.json` is generated correctly with auth wrapping, toolchain PATH, and
uppercased env vars. Once Google enables MCP for personal accounts, it should work
without any changes to Atmos.

**Recommendation:** Use `gemini-cli` provider for prompt-only queries (no MCP) when
leveraging the free personal Google account tier. For MCP-enabled workflows, use
`claude-code` (recommended) or `codex-cli` instead — both have full MCP support with
their subscription-based auth.

**Codex CLI approach:**
Codex CLI only reads MCP servers from `~/.codex/config.toml` (global config only — no
project-level config discovery, and `-c` flag overrides do NOT register MCP servers as
tools). Atmos writes MCP servers to `~/.codex/config.toml` with backup/restore:

1. Back up the existing `~/.codex/config.toml` content (if any).
2. Append MCP server TOML sections with auth wrapping, toolchain PATH, and env vars.
3. Inject all `ATMOS_*` env vars (e.g., `ATMOS_PROFILE`) into each server's env section.
4. After Codex exits, restore the original config file.

```toml
# Generated ~/.codex/config.toml example:
[mcp_servers.aws-billing]
command = "atmos"
args = ["auth", "exec", "-i", "core-root/terraform", "--",
        "uvx", "awslabs.billing-cost-management-mcp-server@latest"]

[mcp_servers.aws-billing.env]
AWS_REGION = "us-east-1"
ATMOS_PROFILE = "managers"
PATH = "/toolchain/bin:/usr/local/bin:/usr/bin"
```

**Key findings during Codex CLI MCP testing (2026-04-01):**

1. **`--full-auto` does NOT auto-approve MCP tool calls** — it only auto-approves file
    writes and shell commands. MCP tool calls require explicit approval or
    `--dangerously-bypass-approvals-and-sandbox`. Atmos passes that flag only when the
    user opts in with `full_auto: true`; configuring MCP servers alone does not disable
    Codex approvals or its sandbox.

2. **Codex CLI output format differs from API docs** — The JSONL events use
    `item.type="agent_message"` with text directly on `item.text`, not the documented
    `item.type="message"` with nested `item.content[].text` array. `ExtractResult()`
    handles both formats.

3. **Project-level `.codex/config.toml` is not supported** — Codex CLI only reads from
    `~/.codex/config.toml`. The initial temp-dir approach (writing `.codex/config.toml`
    and setting `cmd.Dir`) did not work. `-c` flag overrides also don't register MCP
    servers — they are visible in config but not loaded as tools at runtime.

4. **`uvx` must be on PATH** — When `uvx` is only available in the Atmos toolchain,
    the PATH env var must be injected into each MCP server's config via toolchain PATH
    resolution.

5. **Codex CLI MCP servers do NOT inherit the parent process environment** — Unlike
    Claude Code (where `cmd.Env` is nil, causing Go to inherit the parent env), Codex
    CLI's MCP server subprocesses only receive env vars explicitly configured in the
    `[mcp_servers.<name>.env]` TOML section. `ATMOS_PROFILE` and other `ATMOS_*` vars
    must be injected so `atmos auth exec` can discover the auth config. Without this,
    auth fails with "identity not found" because `atmos` can't find the profile-based
    auth configuration.

**Also shipped:**
- MCP server routing and registration is skipped for CLI providers (`isCLIProvider()`).
- AI provider name shown in output: `ℹ AI provider: codex-cli`.
- MCP server count shown: `ℹ MCP servers configured: 8 (in ~/.codex/config.toml)`.
- Global config backup/restore ensures user's existing Codex config is preserved.

**Summary of MCP config delivery per provider:**

| Provider    | Config Method                   | Approval Flag                                | Config Location                            |
|-------------|---------------------------------|----------------------------------------------|--------------------------------------------|
| Claude Code | `--mcp-config <temp-file>`      | `--dangerously-skip-permissions`             | Temp `.mcp.json` file                      |
| Codex CLI   | Write to `~/.codex/config.toml` | `--dangerously-bypass-approvals-and-sandbox` (only with `full_auto: true`) | Global config (backup/restore)             |
| Gemini CLI  | `.gemini/settings.json` in cwd  | `--approval-mode auto_edit`                  | Current working directory (backup/restore) |

**Auth handling:**

The exported `.mcp.json` already handles auth correctly:

```json
{
  "mcpServers": {
    "aws-billing": {
      "command": "atmos",
      "args": ["auth", "exec", "-i", "readonly", "--",
                "uvx", "awslabs.billing-cost-management-mcp-server@latest"],
      "env": { "AWS_REGION": "us-east-1" }
    }
  }
}
```

When the CLI tool (Claude Code) starts this MCP server, `atmos auth exec` handles:
- SSO authentication via the configured identity chain
- Writing isolated credential files to `~/.aws/atmos/<realm>/`
- Setting `AWS_SHARED_CREDENTIALS_FILE`, `AWS_CONFIG_FILE`, `AWS_PROFILE`
- The MCP server's AWS SDK picks up credentials automatically

**Toolchain:**

When Atmos manages MCP servers directly (API providers), it uses `WithToolchain` to
prepend the Atmos toolchain PATH to the subprocess environment. This makes `uvx`/`npx`
available even if not on the system PATH.

When the CLI tool (Claude Code) manages MCP servers via `.mcp.json`, it starts them
as its own subprocesses — and doesn't know about the Atmos toolchain PATH. If `uvx` is
only available in the toolchain bin directory, the MCP server will fail to start.

**Solution:** Before generating the temp `.mcp.json`, resolve the toolchain PATH via
`resolveToolchain()` and inject it into each server's `env` section:

```json
{
  "mcpServers": {
    "aws-billing": {
      "command": "atmos",
      "args": ["auth", "exec", "-i", "readonly", "--",
                "uvx", "awslabs.billing-cost-management-mcp-server@latest"],
      "env": {
        "AWS_REGION": "us-east-1",
        "PATH": "/Users/user/.atmos/toolchain/bin:/usr/local/bin:/usr/bin"
      }
    }
  }
}
```

This ensures the CLI tool's MCP subprocess can find `uvx` regardless of whether the
user has it on the system PATH or only in the Atmos toolchain.

**Implementation (shipped):** The `BuildMCPJSONEntry` function in `pkg/mcp/client/mcpconfig.go`:
1. Resolves toolchain via `dependencies.LoadToolVersionsDependencies` + `NewEnvironmentFromDeps`.
2. Extracts the toolchain PATH from `resolver.EnvVars()`.
3. Prepends it to the `PATH` in each server's `env` map via `injectToolchainPATH()`.
4. Uppercases all env var keys via `copyEnv()` (Viper lowercases YAML keys).
5. Deduplicates PATH entries via `deduplicatePATH()`.

**Atmos tools via MCP (future):**

To expose native Atmos tools (describe_component, list_stacks, etc.) to CLI providers:
1. Start `atmos mcp start` as a background MCP server process.
2. Add it to the generated MCP config as a local server entry.
3. The CLI tool connects to it alongside the external MCP servers.

This is optional — many use cases only need external MCP servers (AWS billing, security).

### Phase 4: Auto-Detection and Smart Defaults

**Auto-detection (shipped):** When `default_provider` is unset, `ai.GetProvider`
(`pkg/ai/factory.go`) probes `PATH` for CLI tools in order — `claude-code` → `codex-cli`
→ `copilot-cli` → `gemini-cli` (`copilot-cli` was added to the chain after this section was
originally written) — and uses the first one found, falling back to `anthropic` if none are
installed. This makes `ai: { enabled: true }` alone enough to start using an already
authenticated CLI tool, with no `default_provider` or `api_key` required. The resolved
provider is written back onto `atmosConfig.AI.DefaultProvider` once, early in each command
(`atmos ai chat`/`ask`/`exec`, and the `--ai` flag's `ValidateAIConfig`), so the MCP
tool-registry skip, the chat TUI's provider picker, and exec-mode metadata all stay
consistent with whichever provider was actually selected.

**Still planned:**
- Interactively prompt for an API key when no CLI tool is found and no provider is configured
  (rather than erroring with the anthropic API-key message).
- Display provider and cost info in `atmos ai` output.
- Session continuity via `--resume` for Claude Code and Codex CLI.

### Interactive Approval and Progress (Claude Code)

**Goal:** `atmos ai ask` with the `claude-code` provider is interactive. When Claude needs a
tool that is not already allowed, the user decides in the terminal and Claude continues in the
same run.

**Requirements:**

1. Atmos runs Claude Code with `--input-format stream-json --output-format stream-json --verbose
    --permission-prompt-tool stdio`. Atmos parses the event stream incrementally.
2. Each permission request from Claude goes through the Atmos permission system
    (`ai.tools.mode`, `allowed`, `restricted`, `blocked`, and the persistent cache in
    `.atmos/ai.settings.local.json`). When approval is needed, Atmos shows its own prompt with the
    tool and its parameters: Allow once, Always allow <scope>, Deny once,
    Always deny <scope>.
3. "Always allow" for `Bash` is scoped to the exact command, for example
    `Bash(atmos list stacks)`. A different command prompts again.
4. A denial is returned to the model so it can continue and explain. Ctrl-C at the prompt aborts
    the run.
5. Progress events drive a spinner on stderr: "Thinking…" while the model works, updated to the
    tool in progress ("Running atmos list stacks…"). The spinner pauses while a prompt is on
    screen. The answer is written to stdout, so piping stays clean. Non-interactive
    environments get no animation.
6. When approval is needed and no terminal is available, the command fails with an error and
    hints: run in a terminal, set `ai.tools.mode: allow` or `yolo`, or add the tool to
    `ai.providers.claude-code.allowed_tools`.
7. `ai.timeout_seconds` counts the AI's working time. Time spent waiting at an approval prompt
    does not count.
8. An empty answer, for example when Claude reaches `max_turns`, is an error with a hint to
    raise `ai.providers.claude-code.max_turns`.

9. The approval prompt shows the request in a block that wraps to the terminal width: the tool, why
   it is needed, and the command in its own panel. A one-line receipt replaces the prompt after the
   user decides, and the safe choice, Allow once, is the default.
10. When the model needs the user to choose or confirm, it uses Claude Code's `AskUserQuestion`
    tool. Atmos shows the question as a selection list (with an "Other…" option for free text and
    multi-select support) and returns the answers in the tool input. A question is not a permission
    request, so `ai.tools.mode` and the allowed and blocked lists do not apply to it. Without a
    terminal, the model is told nobody can answer and continues.
11. After an answer, `ask` offers a follow-up prompt when stdin and stdout are terminals and the
    command is not running in CI. Each follow-up carries the earlier turns as context.
12. Answers are Markdown. The response style is part of the system prompt, sent with
    `--append-system-prompt` for `claude-code` and in the message for providers without a plain
    system-prompt method.

**User-visible change:** Configurations with `mcp.servers` no longer get
`--dangerously-skip-permissions` for `chat`, `ask`, and `exec`. Previously, the same MCP configuration
implicitly approved all Claude Code tools. All three commands now use the Atmos permission system for delegated requests.
The default `require_confirmation` mode fails without a terminal when approval is needed, so
existing unattended `exec` jobs must configure an explicit policy. Set `ai.tools.mode: allow`
to avoid prompting while retaining blocked-tool enforcement, or pre-approve specific tools with
`ai.providers.claude-code.allowed_tools`. The `yolo` mode bypasses every permission check.
See the [automation migration example](https://atmos.tools/cli/commands/ai/exec#claude-code-tool-permissions).
This is an ungated behavior change: edition pins cannot restore the old MCP approval bypass.

**Scope:** Claude Code permission enforcement applies to `chat`, `ask`, and `exec`. Only `ask`
shows the progress spinner. Other CLI providers keep their existing approval behavior.

---

## Limitations and Trade-offs

### Limitations

1. **No tool-use loop** — Claude Code's `-p` mode runs its own tool loop internally.
    Atmos cannot inject custom tools mid-conversation (but can provide them via MCP).
2. **Streaming is parsed for Claude Code `chat`, `ask`, and `exec` only** — Atmos parses the `stream-json` event
    stream to drive approvals and the progress spinner. Output is still presented as a single
    answer, not streamed token by token, and other CLI providers complete before output is
    available.
3. **Binary dependency** — Users must have `claude` or `gemini` installed. Not all
    environments (CI/CD containers) will have them.
4. **Version coupling** — Claude Code's `-p` output format could change between versions.
    Atmos needs to handle format evolution gracefully.
5. **Rate limits** — Subscription rate limits may be lower than API rate limits for
    high-volume usage.
6. **Gemini CLI MCP blocked for all personal accounts** — Google disables MCP on the
    server-side proxy for `oauth-personal` auth. This affects ALL personal `@gmail.com`
    accounts regardless of subscription tier (free, Gemini Advanced, Gemini 3 Pro) —
    the restriction is based on account type, not payment level. MCP servers configured
    in `.gemini/settings.json` are visible to Gemini but cannot be invoked as tools.
    Switching to `gemini-api-key` auth enables MCP but makes the provider functionally
    equivalent to the existing `gemini` API provider. The `gemini-cli` provider works
    for prompt-only queries without MCP. See Phase 3 section for full details.

### Trade-offs

|                         | API Providers                            | Local Providers                      |
|-------------------------|------------------------------------------|--------------------------------------|
| **Control**             | Full control over prompts, tools, tokens | Limited to CLI flags                 |
| **Cost predictability** | Pay-per-use (variable)                   | Fixed subscription (predictable)     |
| **CI/CD**               | Works everywhere with env var            | Requires CLI installation + auth     |
| **Tool execution**      | Atmos tools run in-process               | Tools run inside Claude Code process |
| **Latency**             | Direct API call                          | Subprocess spawn + API call          |

### Recommended Usage

- **Interactive development with MCP** → Claude Code provider (subscription, rich features, full MCP)
- **CI/CD pipelines** → API providers (env var auth, no interactive login)
- **Cost-conscious users (no MCP)** → Gemini CLI provider (free tier, prompt-only)
- **MCP with OpenAI** → Codex CLI provider (ChatGPT subscription, full MCP client + server)
- **Enterprise** → API providers or Bedrock (compliance, audit trails)

---

## References

### Claude Code

- [Claude Code CLI Reference](https://docs.anthropic.com/en/docs/claude-code/cli-reference)
- [Claude Code Non-Interactive Mode](https://docs.anthropic.com/en/docs/claude-code/cli-usage#non-interactive-mode)
- [Claude Agent SDK](https://docs.anthropic.com/en/docs/agents/agent-sdk)

### OpenAI Codex CLI

- [OpenAI Codex CLI](https://github.com/openai/codex)
- [Codex CLI Non-Interactive Mode](https://developers.openai.com/codex/noninteractive)
- [Codex CLI Reference](https://developers.openai.com/codex/cli/reference)
- [Codex CLI MCP](https://developers.openai.com/codex/mcp)
- [Codex CLI Configuration Reference](https://developers.openai.com/codex/config-reference)
- [Codex CLI Advanced Configuration](https://developers.openai.com/codex/config-advanced)
- [Codex SDK](https://developers.openai.com/codex/sdk)

### Gemini CLI

- [Gemini CLI Repository](https://github.com/google-gemini/gemini-cli)
- [Gemini CLI Configuration](https://geminicli.com/docs/get-started/configuration)
- [Gemini CLI MCP Server Setup](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md)
- [Gemini CLI MCP Tutorial](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/tutorials/mcp-setup.md)
- [GitHub MCP Server — Gemini CLI Install Guide](https://github.com/github/github-mcp-server/blob/main/docs/installation-guides/install-gemini-cli.md)

### Atmos

- [Atmos AI PRD](./atmos-ai.md) — Core AI architecture
- [Atmos MCP Integrations PRD](./atmos-mcp-integrations.md) — External MCP servers
- [Atmos AI Global Flag PRD](./atmos-ai-global-flag.md) — `--ai` and `--skill` flags

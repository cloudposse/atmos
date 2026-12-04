---
title: MCP for AI Coding Assistants
tags: [AI]
related_docs:
  - label: "MCP commands"
    url: /mcp
  - label: "MCP configuration"
    url: /cli/configuration/mcp
---

# MCP for AI coding assistants

Share the [MCP server definitions](https://atmos.tools/cli/configuration/mcp) in `atmos.yaml` with your coding assistant.
The public AWS documentation servers work without AWS credentials. For
account-specific servers, configure the SSO start URL, permission set, and
account ID in `atmos.yaml`, then run `atmos auth login`.

```shell
atmos init examples/mcp-for-ai-coding-assistants
cd mcp-for-ai-coding-assistants
atmos mcp list
```

Choose the instructions for your client and launch it from the example directory.

## Claude Code

Claude Code reads MCP servers from a `.mcp.json` file in the project root. Atmos generates
this file natively:

```bash
# Generates .mcp.json in the current directory.
atmos mcp export
claude
```

## OpenAI Codex CLI

Codex CLI reads MCP servers from `~/.codex/config.toml`:

```toml
# ~/.codex/config.toml

[mcp_servers.aws-pricing]
command = "atmos"
args = ["auth", "exec", "-i", "readonly", "--",
        "uvx", "awslabs.aws-pricing-mcp-server@latest"]
```

## Google Gemini CLI

Gemini CLI reads MCP servers from `.gemini/settings.json` (project) or
`~/.gemini/settings.json` (user):

```bash
# Per-project
atmos mcp export --output .gemini/settings.json
```

## Guides

- [Inspect an exported MCP server](docs/exported-configuration.md)
- [Choose tools for an assistant session](docs/choose-tools.md)

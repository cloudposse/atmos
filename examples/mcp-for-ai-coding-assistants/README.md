---
title: Share local MCP servers with coding assistants
tags: [AI]
related_docs:
  - label: "MCP commands"
    url: /mcp
  - label: "MCP configuration"
    url: /cli/configuration/mcp
---

# Share local MCP servers with coding assistants

Give developers using Claude Code, Cursor, Gemini CLI, or Codex the same set of
MCP servers. Maintain the server definitions in [atmos.yaml](atmos.yaml) and
generate the configuration for each developer's client.

```shell
atmos init examples/mcp-for-ai-coding-assistants
cd mcp-for-ai-coding-assistants
```

## Host Atmos tools locally

The `atmos` entry in this catalog lets a client launch `atmos mcp start` as a
local subprocess. It exposes tools for inspecting stacks and components over
standard input and output. Test that handshake from the project directory:

```shell
atmos mcp test atmos
```

Other entries launch their own server processes. For example, `aws-docs` runs
the AWS documentation server with `uvx`. To call it from the Atmos AI harness,
see “Use MCP tools from Atmos AI” in the [MCP example README](https://atmos.tools/examples/mcp#readme).

## Distribute the catalog to your client

Choose the [export command](https://atmos.tools/cli/commands/mcp/export) for your client. Each command writes a complete file.
If the destination already contains settings, export to a temporary file with
the same extension and merge the server entries you want to keep.

| Client | Export |
| --- | --- |
| Claude Code | `atmos mcp export` writes `.mcp.json` in the project root. |
| Cursor | `atmos mcp export --output .cursor/mcp.json` |
| Gemini CLI | `atmos mcp export --output .gemini/settings.json` |
| Codex CLI | `atmos mcp export --output codex-mcp.toml`, then copy the generated `mcp_servers` tables into `~/.codex/config.toml`. |

Launch the client from the project directory with `atmos` and `uvx` on its
`PATH`. The public documentation servers work without AWS credentials.
For account-specific servers, set the SSO start URL, permission set, and account
ID in `atmos.yaml`. Set `auth.providers.sso.region` to the region where your AWS
IAM Identity Center instance runs, then run `atmos auth login --identity readonly`
in a terminal before launching the client. When the team changes a server
definition, regenerate the client configuration from the updated checkout.

## Guides

- [Inspect an exported server and set up the pinned toolchain](docs/exported-configuration.md)
- [Choose tools for an assistant session](docs/choose-tools.md)

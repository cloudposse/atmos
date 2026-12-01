---
title: MCP Server Integrations
tags: [AI]
related_docs:
  - label: "MCP commands"
    url: /mcp
  - label: "MCP configuration"
    url: /cli/configuration/mcp
---

# MCP server integrations

Use Atmos to discover and call tools from AWS MCP servers. Start with the
public documentation server. It requires Python 3.10+ and internet access.
The Atmos toolchain supplies `uvx`.

```shell
atmos init examples/mcp
cd mcp
atmos mcp list
atmos mcp test aws-docs
atmos mcp tools aws-docs
```

To ask a question using those tools, configure an
[AI provider](https://atmos.tools/cli/configuration/ai/providers), then run:

```shell
atmos ai ask --mcp aws-docs "How do I configure S3 bucket lifecycle rules?"
```

To query your AWS account, edit the SSO start URL, permission set, and
account ID for the `readonly` identity in `atmos.yaml`. Sign in and try
the billing server:

```shell
atmos auth login
atmos ai ask --mcp aws-billing "What did we spend on EC2 last month?"
```

## Guides

- [Choose an AWS MCP server](docs/server-routing.md)
- [Export the servers to an editor](docs/export-to-an-editor.md)
- [Read documentation and billing results](docs/documentation-and-billing.md)
- [Read security and IAM results](docs/security-and-iam.md)

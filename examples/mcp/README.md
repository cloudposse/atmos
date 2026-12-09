---
title: Distribute MCP server configuration
tags: [AI]
related_docs:
  - label: "MCP commands"
    url: /mcp
  - label: "MCP configuration"
    url: /cli/configuration/mcp
---

# Distribute MCP server configuration

Keep your team's MCP server commands, environment variables, and AWS identity
names in version control. Each developer can use Atmos to turn the same
[`mcp.servers` definitions](atmos.yaml) into a configuration their client can read.

```shell
atmos init examples/mcp
cd mcp
atmos mcp export
```

Open the generated `.mcp.json` and compare two entries. Claude Code can launch
`aws-docs` directly with `uvx`. For `aws-billing`, it launches
`atmos auth exec -i readonly -- uvx …` so Atmos supplies AWS credentials
when the server starts. You can generate and inspect both entries before signing in.

## Guides

- [Share definitions across projects and export them for an editor](docs/export-to-an-editor.md)
- [Browse the AWS servers and optionally call one from Atmos](docs/server-routing.md)
- [See sample documentation and billing responses](docs/documentation-and-billing.md)
- [See sample security and IAM responses](docs/security-and-iam.md)

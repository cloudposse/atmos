---
title: Run, share, and use MCP servers with Atmos
tags: [AI]
related_docs:
  - label: "MCP commands"
    url: /mcp
  - label: "MCP configuration"
    url: /cli/configuration/mcp
---

# Run, share, and use MCP servers with Atmos

Define your team's MCP servers once under [`mcp.servers`](https://atmos.tools/cli/configuration/mcp) in [atmos.yaml](atmos.yaml).
Those definitions tell MCP clients how to launch servers locally, can be exported
for other IDEs and agent harnesses, and are available to the Atmos AI harness.

```shell
atmos init examples/mcp
cd mcp
```

## Run a server locally

The `aws-docs` entry tells the client to launch the AWS documentation server
with `uvx` and communicate over standard input and output. With `uvx` on your
`PATH`, start the server and check the connection:

```shell
atmos mcp test aws-docs
```

To expose Atmos's own tools as a local MCP server, see the
[coding assistants example](../mcp-for-ai-coding-assistants/README.md#host-atmos-tools-locally).

## Distribute the catalog to other clients

```shell
atmos mcp export
```

Open the generated `.mcp.json` and compare two entries. Claude Code can launch
`aws-docs` directly with `uvx`. For `aws-billing`, it launches
`atmos auth exec -i readonly -- uvx …` so Atmos supplies AWS credentials
when the server starts. You can generate and inspect both entries before signing in.

## Use MCP tools from Atmos AI

Set `ANTHROPIC_API_KEY` for the AI provider configured in this example. Ask a
question with an explicit server, or omit `--mcp` to let Atmos select one:

```shell
atmos ai ask --mcp aws-docs "How do I configure S3 bucket lifecycle rules?"
```

## Guides

- [Share definitions across projects and export them for an editor](docs/export-to-an-editor.md)
- [Choose an AWS MCP server for an Atmos AI session](docs/server-routing.md)
- [See sample documentation and billing responses](docs/documentation-and-billing.md)
- [See sample security and IAM responses](docs/security-and-iam.md)

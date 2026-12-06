# Inspect an exported MCP server

`atmos mcp export` produces a `.mcp.json` like this (truncated):

```json
{
  "mcpServers": {
    "aws-pricing": {
      "command": "atmos",
      "args": [
        "auth",
        "exec",
        "-i",
        "readonly",
        "--",
        "uvx",
        "awslabs.aws-pricing-mcp-server@latest"
      ],
      "env": {
        "AWS_REGION": "us-east-1",
        "FASTMCP_LOG_LEVEL": "ERROR",
        "PATH": "<toolchain path>:..."
      }
    }
  }
}
```

Two things to notice:

1. Servers **with** `identity` (`aws-pricing` and the rest) get wrapped in
    `atmos auth exec -i readonly --`. When the AI CLI starts the subprocess, Atmos Auth
    resolves credentials and writes them into the subprocess environment.
2. Every server's `env.PATH` includes the Atmos toolchain directory so `uvx` resolves
    regardless of the user's system `PATH`.

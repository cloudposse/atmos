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
        "FASTMCP_LOG_LEVEL": "ERROR"
      }
    }
  }
}
```

The `aws-pricing` server declares the `readonly` identity, so Atmos wraps its
command with `atmos auth exec -i readonly --` to supply AWS credentials.

The export copies the server’s configured environment variables. This example
leaves `PATH` to the client environment. To use the pinned `uvx` from a Bash
shell, run these commands in the example directory and launch the client
from that shell:

```shell
atmos toolchain install
eval "$(atmos toolchain env --format bash)"
```

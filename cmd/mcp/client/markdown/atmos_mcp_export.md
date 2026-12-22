Export a `.mcp.json` file from the MCP servers configured in `atmos.yaml`.

This enables Claude Code, Cursor, and other MCP-compatible IDEs to use the same
servers. Servers with `identity` are wrapped with `atmos auth exec` for automatic
credential injection.

Env and header values are written as resolved (for example, the result of `!env`).
When a value looks like a secret, the command warns with the server and key names;
do not commit such a file.

**Examples:**
```bash
# Export .mcp.json in the current directory.
atmos mcp export

# Export to a custom path (e.g., for Cursor).
atmos mcp export --output .cursor/mcp.json
```

# Export the servers to an editor

From the initialized example directory, generate a project MCP configuration:

```shell
atmos mcp export
```

Inspect `.mcp.json`. Servers configured with an identity run through
`atmos auth exec`, which supplies the AWS credentials to the server process.
For a Cursor project, choose its configuration path instead:

```shell
atmos mcp export --output .cursor/mcp.json
```

Run the editor from the same project so Atmos can find its configuration.

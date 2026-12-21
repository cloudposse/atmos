Show the connection status of configured MCP servers.

Starts each configured server (or only the servers named as arguments), checks
connectivity, counts available tools, and displays a summary table. Servers are
stopped after the check. An unknown server name is an error.

**Examples:**
```bash
# Show the status of every configured server.
atmos mcp status

# Show the status of specific servers.
atmos mcp status aws-docs aws-pricing
```

**Example output:**
```
NAME              STATUS    TOOLS   DESCRIPTION
aws-eks           running   12      Amazon EKS cluster management
aws-cost-explorer running   7       AWS Cost Explorer
custom-db         error     0       Internal database query server (connection refused)
```

**Status values:**
- `running` — Server started, handshake complete, ping successful
- `degraded` — Server started but ping failed
- `error` — Server failed to start

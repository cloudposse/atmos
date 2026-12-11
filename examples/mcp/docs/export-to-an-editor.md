# Share an MCP server catalog

In this example the catalog lives under `mcp.servers` in [atmos.yaml](../atmos.yaml).
A change there applies to every client the next time someone exports it.

## Reuse the catalog across projects

To share a catalog across repositories, put the `mcp:` block in a versioned
YAML file that each checkout can access. For example, if your team's shared
configuration is checked out under `shared/`, import the catalog from each
project's `atmos.yaml`:

```yaml
import:
  - path: shared/mcp.yaml
```

Keep the `mcp:` and `servers:` keys in the imported file. Projects that use
account-specific servers also need the named Atmos auth identity. This lets
each project supply its own account and permission set for `readonly`.

## Generate client files

From the directory containing `atmos.yaml`, export the catalog for Claude Code
or Cursor:

```shell
atmos mcp export
atmos mcp export --output .cursor/mcp.json
```

Both files contain the same `mcpServers` entries. Export replaces the destination
file, so use a separate output path when merging into existing client settings.
Review configured environment values before sharing an export. For a server
with `identity: readonly`, the generated command requests credentials through
`atmos auth exec` when the client starts the server. To use that identity,
edit [atmos.yaml](../atmos.yaml) first. Under `auth.providers.aws-sso`, set your
IAM Identity Center start URL and region. Under `auth.identities.readonly.principal`,
set `name` to your permission set and `account.id` to your AWS account ID.
Then run `atmos auth login --identity readonly` in a terminal before starting
the editor.

Launch the client from the project directory with `atmos` and `uvx` on its
`PATH`. After updating the shared catalog, rerun the export in each project.

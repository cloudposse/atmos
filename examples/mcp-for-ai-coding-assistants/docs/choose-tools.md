# Choose tools for an assistant session

The `atmos` server runs `atmos mcp start` and exposes commands for inspecting
stack and component configuration. Start your assistant in an Atmos project
with stack manifests when asking about its infrastructure.

Use the public `aws-docs` and `aws-knowledge` servers for documentation.
Account-specific questions need the `readonly` identity configured in
[atmos.yaml](../atmos.yaml). After signing in, try:

| Question | Server |
| --- | --- |
| What did we spend on EC2 last month? | `aws-billing` |
| Which roles have AdministratorAccess attached? | `aws-iam` |
| Is GuardDuty enabled in every region? | `aws-security` |
| Which API calls changed this resource? | `aws-cloudtrail` |

To check what the project exposes before starting the client, run
`atmos mcp list` and `atmos mcp tools aws-docs`.

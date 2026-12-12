# Choose an AWS MCP server

| Server             | Description                           | Credentials |
|--------------------|---------------------------------------|-------------|
| **aws-docs**       | Search and fetch AWS documentation    | No          |
| **aws-knowledge**  | Managed AWS knowledge base (remote)   | No          |
| **aws-billing**    | Billing summaries and payment history | Yes         |
| **aws-pricing**    | Real-time pricing and cost analysis   | Yes         |
| **aws-security**   | Well-Architected security posture     | Yes         |
| **aws-iam**        | IAM role/policy analysis              | Yes         |
| **aws-cloudtrail** | Event history and API auditing        | Yes         |
| **aws-api**        | Direct AWS CLI access (read-only)     | Yes         |

Run `atmos mcp list` to see the configured servers. With an AI provider configured,
try a documentation question, then select a server explicitly:

```shell
atmos ai ask "How do I configure S3 bucket lifecycle rules?"
atmos ai ask --mcp aws-docs "How do I configure S3 bucket lifecycle rules?"
```

For an account-specific question, configure the example's `readonly` identity
and sign in with `atmos auth login`. Use `--mcp aws-billing` for a billing
summary, `--mcp aws-security` to inspect GuardDuty coverage, or `--mcp aws-iam`
to find roles with administrative permissions. The answers depend on your account.

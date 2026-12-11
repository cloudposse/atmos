# Read security and IAM results

These are recorded examples with redacted account details. The selected servers,
answers, and timings will vary with your question and AWS account.

## Security audit

[//]: # (editorconfig-checker-disable: Preserve literal output alignment.)
```text
$ atmos ai ask "Is GuardDuty enabled in all regions?"

ℹ MCP routing selected 2 of 8 servers: aws-api, aws-security
ℹ AI tools initialized: 18
👽 Thinking...

  ## ❌ GuardDuty is NOT Enabled in All Regions

   GuardDuty is only enabled in 1 out of 34 regions checked.

  ### ✅ Enabled (1 region)

   Region    │ Detector ID
  ───────────┼────────────────────────────────────
   us-east-2 │  <detector-id-redacted>

  ### ❌ Not Enabled (33 regions)

   ap-south-1, ap-southeast-1, eu-central-1, eu-west-1, us-east-1,
   us-west-2, ... (28 more)

  ### 🔒 Recommendations
    1. Enable GuardDuty in all active regions
    2. Use delegated administrator via AWS Organizations
    3. Consider AWS Security Hub to aggregate findings
    4. Prioritize us-east-1, us-west-2, eu-west-1

  ---
  ## Tool Executions (4)
  1. ✅ aws-api → call_aws (400ms)
  2. ✅ aws-api → call_aws (14ms)
  3. ✅ aws-api → call_aws (7ms)
  4. ✅ aws-api → call_aws (9450ms)
```
[//]: # (editorconfig-checker-enable)

## IAM audit

[//]: # (editorconfig-checker-disable: Preserve literal output alignment.)
```text
$ atmos ai ask "List all IAM roles with admin access"

ℹ MCP routing selected 1 of 8 servers: aws-iam
ℹ AI tools initialized: 39
👽 Thinking...

  ## 🔐 IAM Roles with Admin Access

  ### Direct AdministratorAccess Policy (4 attachments)

   Role Name                                        │ Trust Principal
  ──────────────────────────────────────────────────┼───────────────────────────
    AWSReservedSSO_AdministratorAccess_...          │ AWS SSO (SAML Federation)
    AWSReservedSSO_RootAccess_...                   │ AWS SSO (SAML Federation)
    AWSReservedSSO_TerraformApplyAccess_...         │ AWS SSO (SAML Federation)
    AWSReservedSSO_TerraformApplyAccess-Core_...    │ AWS SSO (SAML Federation)

  ### 📋 Summary

   Category                                  │ Count
  ───────────────────────────────────────────┼──────────
   Full Admin (AdministratorAccess policy)   │ 4 roles
   Broad Terraform/State access (elevated)   │ 4 roles
   AWS Service-Linked Roles (scoped)         │ 13 roles

  ---
  ## Tool Executions (2)
  1. ✅ aws-iam → list_roles (314ms)
  2. ✅ aws-iam → list_policies (174ms)
```
[//]: # (editorconfig-checker-enable)

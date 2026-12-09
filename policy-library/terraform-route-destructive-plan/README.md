---
title: Route destructive production plans
description: Select a protected CI environment when Terraform plans to delete or replace a managed production resource.
command: atmos terraform plan app -s prod
tags:
  - Terraform
  - GitHub Actions
related_docs:
  - label: Route an apply using a plan policy
    url: /policies/configuration#route-an-apply-using-a-plan-policy
  - label: Saved Terraform plans
    url: /policies/terraform-plan
---

# Route destructive production plans

A component can stay in the stack while Terraform replaces a resource inside it. Use the saved plan to choose which environment gates the apply.

## Contract

| Field | Value |
|---|---|
| Input | `terraform.plan` for the stack named `prod` |
| Engines | CEL and Starlark |
| Action | `set_outputs` |
| Output | `environment=prod-destroy` when any managed resource has a `delete` action, including either replacement order |

## Configuration

Set `match.stacks` to your production stack names and `outputs.environment` to your protected environment. Enable CI outputs for the plan job. In GitHub Actions, configure required reviewers on that environment. Ordinary updates leave the output unset, so configure the normal environment as the workflow fallback.

## Policy

Copy the [CEL policy](https://atmos.tools/policies/library/terraform-route-destructive-plan/policy.yaml) or the [Starlark variant](https://atmos.tools/policies/library/terraform-route-destructive-plan/variants/starlark/policy.yaml). Both select the same output.

## Use

From a reviewed checkout, install one variant in your governing policy directory.

```shell
mkdir -p policy.d
cp policy-library/terraform-route-destructive-plan/policy.yaml policy.d/terraform-route-destructive-plan.yaml
export ATMOS_POLICY_DIR="$PWD/policy.d"
atmos policy check --syntax-only
```

Expose the plan step's output as a job output. In the same workflow, use `needs: plan` and `environment: ${{ needs.plan.outputs.environment }}` on the apply job. Across separate workflow runs, carry the route with the corresponding saved plan. See the [workflow example](https://atmos.tools/policies/configuration#route-an-apply-using-a-plan-policy) and [enforcement configuration](https://atmos.tools/policies/configuration#enforcement).

## Tests

The [fixtures](https://atmos.tools/policies/library/terraform-route-destructive-plan/tests/cases.json) cover a delete, both replacement orders, an in-place update, an empty plan, and a delete in a development stack. An `allow` result selects the output. A `not_applicable` result leaves it unset.

```shell
atmos policy test policy-library/terraform-route-destructive-plan/tests/cases.json
```

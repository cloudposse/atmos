---
title: Terraform Stacks HCL in Atmos
related_docs:
  - label: Terraform Stacks HCL
    url: /components/terraform/hcl-stacks
  - label: Stack Configuration
    url: /stacks
---

# Terraform Stacks HCL in Atmos

This example uses one [component configuration](payments/main.tfcomponent.hcl) in three [Atmos stacks](https://atmos.tools/stacks). The `network` component publishes a CIDR, and `app` consumes it through `component.network.cidr`. Both modules use the built-in `terraform_data` resource and run locally without cloud credentials.

| Atmos stack | How Atmos constructs it | Network CIDR |
| --- | --- | --- |
| `dev` | Automatically discovers the [HCL deployment](payments/deploy.tfdeploy.hcl). Discovery is read-only for this stack. | `10.10.0.0/16` |
| `production` | [Imports the HCL deployment](stacks/production.yaml) named `prod` with `tfdeploy://`. Its components appear under the importing name. | `10.20.0.0/16` |
| `sandbox` | [Imports the component declarations](stacks/sandbox.yaml) with `tfcomponent://` and binds the HCL variable from Atmos stack vars. | `10.30.0.0/16` |

## Run the example

Use OpenTofu on PATH and an Atmos binary built from this branch. From the repository root, build the local plugin and enter the example directory.

```sh
atmos plugin build plugins/stack-adapter
cd examples/hcl-stacks
atmos list instances
atmos describe component network -s sandbox
```

The inventory contains six instances. Apply the production stack to create the network output first and pass it to the app. The output command should print `10.20.0.0/16`.

```sh
atmos terraform apply --all -s production -- -auto-approve
atmos terraform output app -s production -- -raw received
atmos terraform destroy --all -s production -- -auto-approve
```

The [Atmos configuration](atmos.yaml) explicitly enables execution for `production` and `sandbox`. Each component has its own local state under `state/<stack>/<component>/`. To run with Terraform instead, change `components.terraform.command` to `terraform` before the first apply.

## Native Atmos manifests in HCL

Atmos also accepts native HCL manifests in explicitly configured stack paths.
For example, this is the native HCL equivalent of `stacks/production.yaml`:

```hcl
stack "production" {
  import = [{ path = "tfdeploy://payments", deployment = "prod" }]
}
```

To try it, replace the YAML manifest with `stacks/production.atmos.hcl` and add
`"*.atmos.hcl"` to `stacks.included_paths`. A single file can define several named
`stack` blocks. Each is an independent Atmos stack. Imports of local HCL
catalog files select a single manifest. Use a single stack block or a bare
manifest body in each imported catalog file. Attributes support pure expressions such as `join("-", ["payments", "api"])`
and Atmos functions such as `atmos::env("AWS_REGION")`.

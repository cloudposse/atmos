# Stack Adapter

This experimental Atmos plugin reads component and deployment declarations from local HashiCorp Terraform Stacks HCL. It exposes each component as a separate Atmos Terraform instance with its own workdir, backend, and dependency edges.

## Run from a checkout

Build Atmos from this branch and build the package with `atmos plugin build plugins/stack-adapter`. Select the local package in the project's `atmos.yaml`. The example enables both import schemes and scans for deployments under `infrastructure/`.

```yaml
plugins:
  packages:
    stack-adapter:
      path: /absolute/path/to/atmos/plugins/stack-adapter

components:
  terraform:
    command: tofu
    tfdeploy:
      enabled: true
      discovery:
        enabled: true
        included_paths: ["infrastructure/**"]
      managed_stacks:
        production: state
    tfcomponent:
      enabled: true
```

Run `atmos list instances` to see the inventory. The discovery globs select Stack directories containing a matching `*.tfdeploy.hcl` file. Once selected, a directory contributes all of its `*.tfdeploy.hcl` and `*.tfcomponent.hcl` files. To omit a Stack from automatic discovery, exclude its directory. Excluding one file still allows a sibling deployment file to select the directory. A deployment named `prod` contributes the stack `prod`. The component catalog provider serves explicit imports only. Both schemes work when automatic discovery is disabled.

## Place HCL components into a YAML stack

```yaml
name: production
import:
  - path: tfdeploy://infrastructure/payments
    deployment: prod
```

The deployment binds HCL inputs, and the importing stack supplies the Atmos name. This example puts every component from `prod` into `production` and suppresses its duplicate discovery entry. Omit the selector when the root has exactly one deployment.

```yaml
name: sandbox
vars:
  cidr: 10.30.0.0/16
import:
  - tfcomponent://infrastructure/payments
```

A component import reads the component declarations independently of deployment files. A direct module input such as `network_range = var.cidr` can receive an inherited Atmos stack variable. Explicit import `inputs` override deployment bindings. For direct variable references, inherited Atmos vars fill omitted bindings, followed by HCL variable defaults. Component-level YAML vars override individual module inputs. The [payments fixture](fixtures/payments) illustrates a second module consuming an applied output.

## Execution and state

Execution requires an entry under the selected provider's `managed_stacks` for the **final Atmos stack name**. Declare ownership only for infrastructure managed by Atmos. HCP-owned deployments may be inventoried. Keep execution and state for those deployments in HCP.

A string value selects a project-relative local state directory. Atmos adds the stack and component names and applies Terraform's workspace selection. For an explicit backend, specify each component's backend configuration instead:

```yaml
managed_stacks:
  production:
    network:
      backend_type: s3
      backend:
        bucket: example-iac-state
        key: production/network.tfstate
        region: us-east-1
```

Choose distinct state destinations per instance. Changing a stack name, workspace, or backend requires reviewing the resulting state identity. Imports do not migrate state. The adapter does not download HCP state.

A component output reference contributes an Atmos dependency. Atmos reads the producer’s applied state when resolving the consumer’s input. An explicit `depends_on` contributes ordering only. Use `atmos terraform apply --all -s production` for an ordered first deployment. An isolated consumer plan needs its producer's output to exist already.

## Supported HCL subset

- Local module sources, multiple files per root, literal inputs, variable bindings, direct component outputs, simple local aliases, and explicit ordering dependencies.
- Static provider slots with flat configuration attributes. The local module must declare the matching provider source and enforce the Stack's version constraint when one is supplied. Preparation writes provider configuration into the isolated workdir. Provider attributes can reference bound variables or component outputs.
- Unsupported HCL produces diagnostics. Dynamic expansion, arbitrary expressions over component outputs, remote module sources, nested Stack configurations, deployment orchestration, HCP identities and stores, and cross-Stack publication are outside the executable subset. Discovery requires enumerable components, deployments, and inputs. A root that requires HCP-only services can fail during discovery if its inputs require those services to evaluate.

Run `atmos plugin test plugins/stack-adapter --integration` with Terraform or OpenTofu on PATH to exercise discovery, both import schemes, apply, output resolution, and destroy against disposable local state.

See the [Atmos component guide](../../website/docs/components/terraform/hcl-stacks.mdx) for a worked HCL-to-Atmos mapping and the distinction between module actions and Atmos custom commands.

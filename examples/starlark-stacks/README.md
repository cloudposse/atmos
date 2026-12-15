---
tags: [Automation]
related_docs:
  - label: Stack discovery
    url: /cli/configuration/stacks
  - label: Describe affected
    url: /cli/commands/describe/affected
  - label: Stack conversion
    url: /cli/commands/stack/stack-convert
---

# Starlark stacks

The production entry in `stacks/deploy/prod.atmos.star` declares the whole application.

```python
apps = module.load("../catalog/apps.star")
apps.web_app("storefront-prod", cidr="10.40.0.0/16", ami_id="ami-0123456789abcdef0", replicas=4)
```

Loading the catalog adds nothing to inventory. Calling `web_app` declares four
components under the calling file. Staging uses its own CIDR and AMI and keeps
the default of two replicas. Production requests four.

## Deploy and destroy a stack

The executable [Custom CLI App](https://atmos.tools/scripting/standalone-cli-apps) calls the [stack lifecycle commands](https://atmos.tools/cli/commands/stack/usage). `./storefront up dev` runs `atmos stack deploy` and `./storefront down dev` runs `atmos stack destroy`. Keep `--dry-run` to preview either operation.

```python
#!/usr/bin/env atmos
def main(args, flags):
    operations = {"up": "deploy", "down": "destroy"}
    verb = args["action"]
    if verb not in operations:
        fail("Choose up or down")
    atmos.stack(operations[verb], flags={"stack": args["environment"], "all": True, "dry-run": flags["dry-run"]})

cli.command(
    description="Manage a storefront environment",
    args=[cli.arg("action", description="up or down"), cli.arg("environment")],
    flags=[cli.flag("dry-run", type="bool")],
    run=main,
)
```

With the candidate `atmos` on PATH, run these commands in this directory.

```shell
./storefront --help
./storefront up dev --dry-run
./storefront down dev --dry-run
./storefront up storefront-prod --dry-run
./storefront down storefront-prod --dry-run
atmos list instances --format json
atmos validate stacks
atmos describe component cluster -s storefront-prod --process-functions=false
atmos describe dependents network -s storefront-prod --process-functions=false
atmos stack plan -s storefront-prod --dry-run
atmos stack export -s storefront-prod --format yaml
atmos stack export -s storefront-prod --format hcl
```

The YAML `dev` and HCL `test` stacks each contain only a network. For
`storefront-prod`, the dry run skips Packer and schedules Terraform `network`,
Terraform `cluster`, then Helmfile `web`. Destruction reverses that order, starting with `web`. The cluster consumes
`network.output("subnet_ids")`. The chart uses `cluster.output("cluster_name")`
as an annotation. Both references survive export.

## Supply the worker image

A separate release job runs `atmos packer init worker-image -s storefront-prod`
and `atmos packer build worker-image -s storefront-prod` with a compatible
EKS-optimized AL2023 x86_64 base image in `PKR_VAR_eks_base_ami`. It reads
the fresh single-region manifest and commits the published ID as `ami_id` in
the entry for that region. To replay only the lookup offline in a fresh checkout,
use the sample manifest and remove the copy afterwards.

```shell
cp -n fixtures/packer-manifest.json components/packer/worker-image/manifest.json
atmos packer output worker-image -s storefront-prod --query '.builds[-1].artifact_id | split(":")[1]'
rm components/packer/worker-image/manifest.json
```

The fixture returns `ami-0123456789abcdef0`. The catalog passes this literal to
`cluster.vars.worker_ami_id`. Terraform sets `aws_launch_template.workers.image_id`
from that variable and pins the managed node group to the template ID and version.
Changing the image version alone leaves the selected AMI unchanged.

The IDs are examples. Real deployment requires AWS credentials, matching regional
images, a VPC with private subnets tagged `Tier=private` in multiple zones, and
`TF_VAR_cluster_role_arn` and `TF_VAR_node_role_arn`. For the first deployment,
apply network and cluster separately, verify ready nodes and access to the private
endpoint, and select the correct kubeconfig context before running
`atmos helmfile apply web -s storefront-prod`. The dry run verifies ordering only.

Change the default replica count in `stacks/catalog/apps.star`, commit, and run
`atmos describe affected --base "$(git rev-parse HEAD^)" --process-functions=false`.
Only the staging web service should change.

## Authoring and export

Include `deploy/**/*.atmos.star` in the [stack discovery patterns](https://atmos.tools/cli/configuration/stacks). Load local
`.star` libraries relative to the calling file with `module.load` or `load`.
Declare stacks directly or call a factory from an entry file. Each call to `component.new` captures its
variables and settings by value. Use `component=` to select the implementation
and `kind=` to override the default Terraform kind. The declaration host has no
process, tool installation, environment, state, or lifecycle APIs. Standalone
Atmos scripts keep their own command and lifecycle APIs.

Pass a Terraform producer's `output("name")` directly in a consumer's variables.
Atmos records a dependency and defers the state lookup. Keep function processing
off for offline inspection. Normal evaluation uses the same function policies as
YAML. Assign the factory result to `app` and call
`app.export(format="yaml")` or `app.export(format="hcl")` after
declaring components to get that entry's current manifest as a string.

The CLI selects the logical stack, including explicitly named parents. Shared
parents support stack-level variables and settings. Export rejects other shared
global sections and conflicting components. Save exports outside discovery paths
to avoid duplicate inventory. Arithmetic and factories produce literal values.
Callbacks, cross-stack outputs, and outputs from other kinds have no supported
encoding and fail during declaration. Edit the factory or its call site directly.

---
title: Starlark stacks
tags: [Automation]
cast:
  file: /casts/examples/starlark-stacks/factory.cast
  title: Declare two components with one Starlark factory
related_docs:
  - label: Stack discovery
    url: /cli/configuration/stacks
  - label: Custom CLI Apps
    url: /scripting/standalone-cli-apps
---

# Starlark stacks

For example, imagine you’re building an online storefront with two web applications — a public shop and an administrative interface. Both follow the same deployment pattern but have different scaling requirements.

Let’s define that architecture as a reusable function.

This local example uses the same provider-free Terraform module in `components/terraform/site` twice. Each instance only echoes its replica count as an output.

In `stacks/catalog/apps.star`, the two calls to `component.new` give each instance its own name and inputs.

```python
def web_app(name, replicas=2):
    app = stack.new(name=name)
    component.new("shop", stack=app, component="site", vars={"replicas": replicas})
    component.new("admin", stack=app, component="site", vars={"replicas": 1})
```

The development entry in `stacks/deploy/dev.atmos.star` keeps the default of two shop replicas.

```python
apps = module.load("../catalog/apps.star")
apps.web_app("dev")
```

Production overrides that default in `stacks/deploy/prod.atmos.star`. The admin site still has one replica.

```python
apps = module.load("../catalog/apps.star")
apps.web_app("prod", replicas=4)
```

Loading the catalog declares nothing. Each call to `web_app` declares a stack without deploying it. Atmos discovers the entries through `deploy/**/*.atmos.star` in `stacks.included_paths`.

From `examples/starlark-stacks`, run these commands with Atmos on your path. They work offline without Terraform or credentials.

```shell
atmos list instances
atmos describe stacks --query 'map_values(.components.terraform | map_values(.vars.replicas))'
```

The first command lists `admin` and `shop` in both stacks. The second shows their replica counts.

```yaml
dev:
  admin: 1
  shop: 2
prod:
  admin: 1
  shop: 4
```

Use `atmos stack export -s prod` for YAML or add `-f hcl` for native HCL.

### Run the local example

The example includes a `storefront` script. This [Custom CLI App](https://atmos.tools/scripting/standalone-cli-apps) calls `atmos stack deploy` for `up` and `atmos stack destroy` for `down`. For a preview with Atmos alone, add `--dry-run` to each command.

```shell
./storefront up dev --dry-run
./storefront down dev --dry-run
```

To run the example, start in a clean checkout with Terraform on your path. The recording uses Terraform 1.13.5. The module writes only local outputs in separate workspaces. It creates no cloud resources.

```shell
./storefront up dev
atmos terraform output shop -s dev
atmos terraform output admin -s dev
```

The shop reports `replicas = 2` and the admin site reports `replicas = 1`. Run the following commands to remove both outputs and check the result.

```shell
./storefront down dev
atmos terraform output shop -s dev -json
atmos terraform output admin -s dev -json
```

Both output commands now return `{}`. The example automatically approves removal of the local outputs for these two instances. Keep approval prompts when adapting the script to manage real resources.

### Use components from a shared library

The local example needs no downloads. Its `atmos.yaml` already sets `components.terraform.base_path` to `components/terraform`.

To use a shared copy of `site`, define two strings above `def web_app` in `stacks/catalog/apps.star`. Set `repo_uri` to the module’s Git URI without a `ref` query parameter and `revision` to the commit SHA from your library repository. A `ref` in the URI takes precedence over `revision`.

Inside `web_app`, replace only the `shop` call with this declaration to pin its [source](https://atmos.tools/cli/commands/terraform/source).

```python
component.new("shop", stack=app, vars={"replicas": replicas},
              source={"uri": repo_uri, "version": revision},
              provision={"workdir": {"enabled": True}})
```

The `source` argument tells `component.new` which revision supplies the code for `shop`. Declaring or discovering the stack does not fetch it. Run [`atmos terraform source pull shop -s dev`](https://atmos.tools/cli/commands/terraform/source/pull) to fetch it explicitly. Where supported, you can configure just-in-time provisioning to fetch the code on first use. The workdir setting keeps each stack’s copy separate.

### Constructor and export limits

`component.new` accepts `name`, `stack`, `kind`, `component`, `vars`, `settings`, `source` and `provision`. Use `component` for the implementation name, `settings.working_directory` for a directory override and `output()` on a Terraform producer to infer a dependency. Other manifest fields such as `env`, `backend` and `hooks` are not constructor keywords.

Use the native keywords for each component kind. Pass a string for each name or path, a dictionary for Helm values or container build options, and lists for Kubernetes paths and inline manifests.

| Kind | Additional keywords |
| --- | --- |
| `helm` | `chart`, `values` |
| `kubernetes` | `paths`, `manifests` (objects or YAML strings) |
| `container` | `image`, `build` |
| `emulator` | `driver` |
| `aws/cloudformation` | `path`, `stack_name` |

Atmos can discover YAML, native HCL and Starlark together. When several files declare the same stack, standalone export preserves supported fields such as `source` and `provision`. It stops with a field-specific error for unsupported sections such as `env` or `backend`. Keep those definitions in their original manifests. `atmos stack convert` translates between YAML and HCL. Neither command generates Starlark code.

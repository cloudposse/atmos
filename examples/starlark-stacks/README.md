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

The storefront has a public shop and an admin site. Both use the same Terraform module in `components/terraform/site`. It echoes the replica count as an output and requires no providers.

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
atmos list instances -f csv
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

Use `atmos stack export -s prod` for YAML or add `-f hcl` for native HCL. A factory can also combine Terraform, Packer and Helmfile. A reference such as `network.output("id")` declares a dependency on another Terraform component in the same stack. Both export formats preserve the lookup.

### Preview deployment and destruction

The `storefront` [Custom CLI App](https://atmos.tools/scripting/standalone-cli-apps) calls `atmos stack deploy` for `up` and `atmos stack destroy` for `down`. Keep `--dry-run` to preview both instances without running Terraform.

```shell
./storefront up dev --dry-run
./storefront down dev --dry-run
```

### Optional remote source

For a project that fetches its Terraform code, set `components.terraform.base_path` in `atmos.yaml` and pass a pinned [source](https://atmos.tools/cli/commands/terraform/source) to the factory's component declaration.

```python
component.new("shop", stack=app, source={"uri": repo_uri, "version": revision},
              provision={"workdir": {"enabled": True}})
```

Set `repo_uri` to a Git URI without a `ref` query parameter and `revision` to the commit. A `ref` in the URI takes precedence over `revision`. Discovery leaves the source untouched. An explicit source pull or the first plan fetches it into a separate workdir for each stack.

### Constructor and export limits

`component.new` accepts `name`, `stack`, `kind`, `component`, `vars`, `settings`, `source` and `provision`. Use `component` for the implementation name, `settings.working_directory` for a directory override and `output()` on a Terraform producer to infer a dependency. Other manifest fields such as `env`, `backend` and `hooks` are not constructor keywords.

Atmos can discover YAML, native HCL and Starlark together. When several files declare the same stack, standalone export preserves supported fields such as `source` and `provision`. It stops with a field-specific error for unsupported sections such as `env` or `backend`. Keep those definitions in their original manifests. `atmos stack convert` translates between YAML and HCL. Neither command generates Starlark code.

# Terramate

The `cloudposse/terramate` plugin adds Terramate stacks to Atmos inventory. The native plugin loads the Atmos base directory as a Terramate project with a Cloud Posse–maintained extraction of Terramate’s Go configuration parser. The [loader source and fork history](internal/tmloader/README.md) identify the upstream revision, license, and local changes. Discovery works without a Terramate CLI installation.

To try a local build, run `atmos plugin build ./plugins/terramate` from the repository root and configure the package in your project's `atmos.yaml`.

```yaml
plugins:
  packages:
    terramate:
      path: /path/to/atmos/plugins/terramate
components:
  terraform:
    terramate:
      enabled: true
      discovery:
        enabled: true
        included_paths: ["live/**"]
        excluded_paths: ["live/sandbox"]
```

Terramate recognizes a stack block in a `.tm` or `.tm.hcl` file. Discovery filters select stack directories relative to the project root. A stack in `live/prod/vpc` appears as component `vpc` in Atmos stack `live-prod`. Use `atmos list instances` to see the inventory. To choose the Atmos stack explicitly, import the directory in a stack manifest.

```yaml
name: production
import:
  - terramate://live/prod/vpc
```

Run `atmos describe component vpc -s production` to inspect its Terramate name, directory, ID, description and tags under `settings.terramate`. Tags also populate `metadata.tags`. Explicit imports work with automatic discovery disabled. The native loader validates the project before directory filtering, so configuration errors elsewhere can surface during an import.

Atmos maps Terramate `stack.watch` entries to `dependencies.files` for both discovered and imported stacks. For example, `watch = ["/shared/network.yaml"]` makes a change to that project-relative file mark the component affected. A path without a leading slash is relative to the Terramate stack directory.

The initial release covers inventory. Continue using the Terramate workflow for code generation, dependency ordering and deployment. Atmos rejects plan, apply and state lookups for these components. Importing a directory leaves its existing backend and workspace under their current ownership.

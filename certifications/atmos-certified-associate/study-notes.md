# Study Notes

> **Draft.** These notes cover the topics of the first sample questions. The full notes, one section per domain,
> are written with the practice exams.

## 2. Stacks: imports, inheritance and deep merge

A stack manifest can import other manifests. Atmos deep-merges the imports first, in the order listed, and then the
importing manifest itself, so the importing manifest has the last word.

```yaml
import:
  - catalog/vpc/defaults   # merged first
vars:
  stage: dev
components:
  terraform:
    vpc:
      vars:
        nat_gateway_enabled: false   # merged last, so this value wins
```

- **Maps** are merged key by key.
- **Lists** follow `settings.list_merge_strategy` in `atmos.yaml`. The default, `replace`, replaces the earlier list
  as a whole. The other strategies are `append` and `merge`.
- **Sections** merge from general to specific: the global section (for example `vars`), then the component-type
  section (for example `terraform.vars`), then the component's own section.

See [Imports](/stacks/imports), [Inheritance basics](/learn/inheritance-basics) and [Variables](/stacks/vars).

## 3. Components

- `metadata.component` names the Terraform folder under the components base path. Several stack components can point
  at one folder, each with its own variables.
- `metadata.inherits` lists components to inherit from. Atmos merges them in order, so a later entry overrides an
  earlier one, and the component's own configuration overrides all of them.
- `metadata.type: abstract` marks a component that only exists to be inherited. It cannot be deployed.

See [Component metadata](/stacks/components/component-metadata).

## Key Concepts Cheat Sheet

| Concept | Remember |
|---|---|
| Merge order of imports | imports in order, then the importing manifest |
| Merge order of sections | global, then component type, then component |
| Lists | replaced by default (`list_merge_strategy: replace`) |
| `metadata.component` | the Terraform folder to run |
| `metadata.inherits` | later entries win; the component's own values win over all |
| `atmos terraform deploy` | plan and apply with `-auto-approve` |
| `!terraform.state` | reads outputs straight from the backend, no Terraform init |
| Custom commands | `commands` in `atmos.yaml` |

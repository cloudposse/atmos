---
title: Generate Files
tags: [Terraform, Automation]
cast:
  file: /casts/examples/generate-files/component-files.cast
  title: atmos generate files
related_docs:
  - label: "Generate Terraform files"
    url: /cli/commands/terraform/generate/files
  - label: "File generation configuration"
    url: /stacks/generate
---

# Generate Terraform files

The [`generate` section](https://atmos.tools/stacks/generate) in `stacks/catalog/demo.yaml` defines a Terraform component.
The `dev` and `prod` stacks supply environment-specific values.

```shell
atmos init examples/generate-files
cd generate-files
mkdir -p components/terraform/demo
atmos terraform generate files demo -s dev --dry-run
atmos terraform generate files demo -s dev
cat components/terraform/demo/locals.tf
```

Compare the generated locals with the template in `stacks/catalog/demo.yaml`.
To see how the values change for production, preview that stack. Then clean up
the files generated for development.

```shell
atmos terraform generate files demo -s prod --dry-run
atmos terraform generate files demo -s dev --clean
```

## Guides

- [Choose a generated file format](docs/content-types.md)
- [Trace stack values into generated files](docs/template-values.md)

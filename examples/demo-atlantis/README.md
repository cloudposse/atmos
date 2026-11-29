---
title: Atlantis
tags: [Automation]
cast:
  file: /casts/examples/demo-atlantis/repo-config.cast
  title: atmos Atlantis repo config
related_docs:
  - label: "Atlantis commands"
    url: /cli/commands/atlantis/usage
  - label: "Atlantis configuration"
    url: /cli/configuration/integrations/atlantis
---

# Example: Demo Atlantis

Generate one Atlantis project from the Atmos stack `demo` and Terraform component `hello`. Its Terraform output is `Hello from Atlantis (demo)`. The example uses local state and requires no cloud account. [Configure the Atmos integration with Atlantis](https://atmos.tools/cli/configuration/integrations/atlantis).

## Try It

```shell
cd examples/demo-atlantis
atmos atlantis build-all
```

Open `atlantis.yaml` and look for project `demo-hello`. It selects Terraform workspace `default` in `components/terraform/hello`, binds `workflow-1`, and requires approval before apply. The same command writes both inputs used by that workflow under the component directory:

- `backends/demo-hello.backend` points Terraform to the demo's state file.
- `varfiles/demo-hello.tfvars.json` supplies the stage and greeting from `stacks/deploy/demo.yaml`.

To generate only the repo configuration, run `atmos atlantis generate repo-config --config-template config-1 --project-template project-1`.

## Run with an Atlantis server

Copy the contents of `examples/demo-atlantis/` into the root of a standalone Git repository. Atlantis reads `atlantis.yaml` from the repository root by default and resolves the project directory `components/terraform/hello` from that root. [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml.html)

Atlantis plans from a checkout of the pull request branch. From the standalone repository root, generate the project and commit its source files and all three generated files together. The example's `.gitignore` excludes `atlantis.yaml`, so stage that file explicitly.

```shell
atmos atlantis build-all
git add -- .gitignore atmos.yaml stacks/deploy/demo.yaml components/terraform/hello/main.tf
git add -f -- atlantis.yaml
git add -- components/terraform/hello/backends/demo-hello.backend \
  components/terraform/hello/varfiles/demo-hello.tfvars.json
git diff --cached
git commit -m "Configure the demo-hello Atlantis project"
```

Push the commit to the pull request branch. Whenever you change the stack or its Atlantis templates, rerun `atmos atlantis build-all` and commit the changed source and generated files together. For example, changing `greeting` in `stacks/deploy/demo.yaml` triggers autoplan, but the plan reads the greeting from the committed `varfiles/demo-hello.tfvars.json`.

The Atlantis server must permit this repository's custom workflow and approval setting. [Atlantis custom workflows](https://www.runatlantis.io/docs/custom-workflows.html) · [Server-side repo configuration](https://www.runatlantis.io/docs/server-side-repo-config.html)

## How the workflow uses the files

In the project directory, the plan stage initializes Terraform with the generated backend, selects `$WORKSPACE`, and plans with the generated var file. It saves the result to Atlantis's `$PLANFILE`. After approval, the apply stage applies that saved plan. The local backend keeps the demo state in `components/terraform/hello/demo-hello.tfstate`.

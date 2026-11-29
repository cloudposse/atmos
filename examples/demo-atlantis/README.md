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

# Run Atmos from Atlantis

This example registers the Atmos component `hello` in stack `demo` as the Atlantis project `demo-hello`. Atlantis handles pull request approvals. Its workflow calls Atmos to plan and apply the component in Terraform workspace `default`. The demo uses local state and requires no cloud credentials. [Atmos integration with Atlantis](https://atmos.tools/cli/configuration/integrations/atlantis)

## Try it locally

From the Atmos repository, generate the Atlantis configuration and open `atlantis.yaml`:

```shell
cd examples/demo-atlantis
atmos atlantis generate repo-config --config-template config-1 --project-template project-1 --stacks demo --components hello
```

The generator writes the Atlantis project for component `hello` in stack `demo`. Atlantis then runs these steps from the repository root, where Atmos discovers `atmos.yaml`:

```shell
# On plan
atmos terraform plan hello -s demo -input=false -out="$PLANFILE"

# On approved apply
atmos terraform apply hello -s demo --planfile "$PLANFILE"
```

Atlantis supplies `$PLANFILE`. Atmos reads the greeting and local backend from `stacks/deploy/demo.yaml`, initializes Terraform, and selects the workspace. The first plan shows `message = "Hello from Atlantis (demo)"`. Apply uses the exact plan saved for review.

## Run with an Atlantis server

Copy the contents of `examples/demo-atlantis/` into the root of a standalone Git repository. Atlantis looks for `atlantis.yaml` there. Put Atmos on the runner's `PATH`. The quickest way to run this example is to put Terraform on `PATH` too. If your project pins Terraform in `dependencies.tools`, Atmos can install it according to the project's toolchain policy. Configure the Atlantis server to allow this repository's custom workflow and approval requirement. [Atmos toolchain configuration](https://atmos.tools/cli/configuration/toolchain) · [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml.html) · [Server-side repository configuration](https://www.runatlantis.io/docs/server-side-repo-config.html)

From that root, generate the Atlantis configuration and commit it with the Atmos stack and component. The example's `.gitignore` excludes `atlantis.yaml`, so stage it explicitly:

```shell
atmos atlantis generate repo-config --config-template config-1 --project-template project-1 --stacks demo --components hello
git add -- .gitignore atmos.yaml stacks/deploy/demo.yaml components/terraform/hello/main.tf
git add -f -- atlantis.yaml
git diff --cached
git commit -m "Configure the demo-hello Atlantis project"
```

Push the commit to your pull request branch. To try a stack change, edit `greeting` in `stacks/deploy/demo.yaml` and push that change. Atlantis's autoplan watches the stack file, and Atmos reads the new value when planning. Regenerate and commit `atlantis.yaml` whenever you change the project or workflow template.

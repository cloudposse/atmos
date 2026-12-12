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

One Terraform component, `hello`, is deployed in two Atmos stacks. Atlantis runs plans on pull requests and applies the reviewed plan after approval. The demo uses separate local state files and requires no cloud credentials. [Atmos integration with Atlantis](https://atmos.tools/cli/configuration/integrations/atlantis)

## Try it locally

Run the generator from this example directory. It writes `atlantis.yaml`.

```shell
atmos atlantis generate repo-config
```

| Atlantis project | Atmos deployment | Terraform workspace | State file |
| --- | --- | --- | --- |
| `demo-hello` | `hello -s demo` | `default` | `demo-hello.tfstate` |
| `qa-hello` | `hello -s qa` | `default` | `qa-hello.tfstate` |

To put only `demo-hello` in the generated file, select the label set on its deployment.

```shell
atmos atlantis generate repo-config --label=atlantis:true
```

The demo sets `metadata.labels.atlantis: "true"` on `hello` in stack `demo`. Add the same label in `stacks/deploy/qa.yaml` and rerun the command to include both.

For `demo-hello`, Atlantis runs these steps from the directory containing `atmos.yaml`.

```shell
# On plan
atmos terraform plan hello -s demo -input=false -out="$PLANFILE"

# On approved apply
atmos terraform apply hello -s demo --planfile "$PLANFILE"
```

Atlantis supplies `$PLANFILE`. Atmos reads the greeting and local backend from `stacks/deploy/demo.yaml`, initializes Terraform, and selects the workspace. The first plan shows `message = "Hello from Atlantis (demo)"`. Apply uses the exact plan saved for review.

## Run with an Atlantis server

Copy the contents of `examples/demo-atlantis/` into the root of a standalone Git repository. Atlantis looks for `atlantis.yaml` there. Put Atmos on the runner's `PATH`. The quickest way to run this example is to put Terraform on `PATH` too. If your project pins Terraform in `dependencies.tools`, Atmos can install it according to the project's toolchain policy. Configure the Atlantis server to allow this repository's custom workflow and approval requirement. [Atmos toolchain configuration](https://atmos.tools/cli/configuration/toolchain) · [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml.html) · [Server-side repository configuration](https://www.runatlantis.io/docs/server-side-repo-config.html)

The demo's local backend stores state in the Atlantis checkout. That state is disposable when Atlantis cleans up the pull request. Configure a persistent backend for real deployments.

From that root, generate the Atlantis configuration and commit it with the Atmos stack and component. The example's `.gitignore` excludes `atlantis.yaml`, so stage it explicitly:

```shell
atmos atlantis generate repo-config
git add -- .gitignore atmos.yaml stacks/deploy components/terraform/hello/main.tf
git add -f -- atlantis.yaml
git diff --cached
git commit -m "Configure Atlantis for the demo and qa stacks"
```

Push the commit to your pull request branch. To try a stack change, edit `greeting` in `stacks/deploy/demo.yaml` and push that change. Atlantis's autoplan watches the stack file, and Atmos reads the new value when planning. After a reviewer approves the pull request, comment `atlantis apply -p demo-hello` on it to apply the reviewed plan. Regenerate and commit `atlantis.yaml` when you add or remove deployments or change their Atlantis configuration.

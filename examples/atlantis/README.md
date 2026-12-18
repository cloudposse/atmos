---
title: Atlantis
tags: [Automation]
cast:
  file: /casts/examples/atlantis/repo-config.cast
  title: Review an Atlantis plan with Gitea and Floci
related_docs:
  - label: "Atlantis commands"
    url: /cli/commands/atlantis/usage
  - label: "Atlantis configuration"
    url: /cli/configuration/integrations/atlantis
---

# Example: Atlantis

Generate [Atlantis projects](https://atmos.tools/cli/configuration/integrations/atlantis)
from Atmos stacks, then review and apply a Terraform plan in a local Gitea pull request.
No cloud account or GitHub token is required.

## What You'll See

- The `hello` component generates two projects, `demo-hello` and `qa-hello`.
- A change to the demo stack triggers a plan for `demo-hello` only.
- Atmos creates the Terraform state bucket in Floci during initialization.
  Applying the reviewed plan creates a separate S3 bucket for the demo.

## Try It

Run these commands from the directory containing this example’s `atmos.yaml`.

### Generate projects without Docker (optional)

Run `atmos atlantis generate repo-config` to write both projects to
`./atlantis.yaml`. Add `--label=atlantis:true` to generate only `demo-hello`.

### Run a local pull request

Install Atmos 1.236.0, Docker with Linux containers, Git, OpenSSL and base64.
If you copy the example to another directory, include the hidden `.atmos.d`
directory and `seed/.terraform.lock.hcl`.

```shell
atmos atlantis up
atmos atlantis open
```

On first startup, `atmos atlantis up` builds the Atlantis runner with the CLI from
`ghcr.io/cloudposse/atmos:1.236.0` and pulls any missing Gitea and Floci images.
Setup runs automatically. To refresh the images yourself, run
`atmos atlantis setup` before the first start or after a reset.

Atmos generates both projects in `.atmos/atlantis/seed/atlantis.yaml` and
commits that YAML unchanged at the root of the Gitea repository. Both projects
share the `atmos` workflow. Each watches its own stack and the shared component.
You can skip local generation. The demo ignores any existing `./atlantis.yaml`.

During the first plan, Terraform downloads the AWS provider and verifies it
against the committed lock file. The demo uses dummy credentials and sends AWS
requests to Floci on a private Docker network. Terraform stores state in Floci.
Only Gitea and Atlantis publish ports on `127.0.0.1`.

The `open` command opens the [Gitea repository](http://127.0.0.1:3002/author/hello)
and [Atlantis dashboard](http://127.0.0.1:4141) in your default browser and returns.
Use `--headless` to check both URLs without launching a browser.

Run `atmos atlantis shell` to explore the running Atlantis container.
Type `exit` to return to your terminal and leave Atlantis running.

Run `atmos atlantis logs` to see webhook deliveries and project activity from
the local Atlantis container. It shows selected events from
`atmos container logs atlantis -s local` and exits.

Use `atmos atlantis logs --follow` (or `-f`) in a second terminal to watch
events as they happen. Follow mode uses `jq` to filter the stream. Press
Ctrl-C to stop watching without stopping the demo.

Open a pull request and watch [the plan in Gitea](http://127.0.0.1:3002/author/hello/pulls/1).

```shell
atmos atlantis validate
```

Review the demo change, planned output and saved plan digest. To apply that plan,
replace `REVIEWED_SHA` with the full Git revision printed by `validate`.

```shell
atmos atlantis approve --revision=REVIEWED_SHA
```

Atlantis applies only the reviewed `demo-hello` plan. QA stays untouched.

## Stop, resume or reset

`atmos atlantis down` stops the three containers and releases their ports.
Run `atmos atlantis up` to resume the same pull request, saved plan and
Terraform state. A previous approval stays consumed.

Docker keeps the stopped containers, private network and two data volumes.
Keep `.atmos/atlantis/` with the example. It holds the local credentials,
project identity and review records. Removing containers or pruning Docker
storage can break the saved demo.

**Both reset commands permanently delete the local Gitea repository, saved
plans, and Terraform state.** Choose one only if you want to discard the demo.

```shell
atmos atlantis reset       # Delete the demo and leave it stopped
atmos atlantis up --reset  # Delete the demo and start a fresh one
```

## Key Files

| File | Purpose |
|------|---------|
| `atmos.yaml` | Configures the stacks and Atlantis integration |
| `.atmos.d/atlantis.yaml` | Defines the example commands |
| `stacks/deploy/demo.yaml` | Sets the greeting and label for the demo project |
| `stacks/deploy/local.yaml` | Defines Gitea, Atlantis and Floci |
| `seed/backend.yaml` | Enables automatic S3 backend provisioning |
| `seed/.terraform.lock.hcl` | Pins the AWS provider version and checksums |
| `scripts/atlantis.star` | Orchestrates planning, review and apply |
| `image/Dockerfile` | Adds Atmos to the official Atlantis image |
| `image/repos.yaml` | Allows the demo repository to define custom workflows |
| `scripts/docker.star` | Builds the image and manages local services |
| `scripts/gitea.star` | Creates accounts, seeds the repository and manages pull requests |
| `scripts/common.star` | Shares paths and command execution |
| `tests/` | Lifecycle, repository generation, approval and private S3 tests |

## Optional integration checks

Maintainers can check Floci at each stage of a running demo. These tests require
a runner with signed S3 reads. The requests run inside Atlantis on the private
network. The walkthrough runs without them.

| When | Command |
|------|---------|
| After `up` | `atmos atlantis test floci --phase empty` |
| After `validate` | `atmos atlantis test floci --phase planned` |
| After `approve`, before `down` | `atmos atlantis test floci --phase applied` |

Each check verifies that QA has no buckets. The applied check also reads the
demo state, requests a second plan in Gitea and verifies that the plan reports
no changes and the state lineage stays the same. It never applies a plan.

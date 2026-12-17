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

> The full walkthrough needs a host CLI with managed networks, private emulator
> ports and HTTP redirect controls. Both `setup` and `up` check the host before
> contacting Docker. The container uses Atmos 1.235.1 independently of the host.
> You can still generate projects locally without Docker.

Copy this directory, including `.atmos.d`, to any working directory. Install Atmos,
Docker with Linux containers, Git, OpenSSL and base64. On startup, `up` builds the Atlantis
image using Docker’s layer cache and pulls any missing Gitea and Floci images.
The image copies the published Atmos CLI and the server policy into the
official Atlantis image. No Go toolchain or Atmos checkout is required.
During the first plan, Terraform downloads the AWS provider and verifies
it against the committed lock file. The demo uses dummy credentials and sends
AWS requests to Floci on a dedicated Docker bridge. Only Gitea and Atlantis
publish ports on `127.0.0.1`. Atmos checks those ports directly. Terraform stores
state in Floci on the demo network.

```shell
atmos atlantis up
atmos atlantis open
```

To refresh the images explicitly, run `atmos atlantis setup` while the stack is stopped.

`up` generates both projects in `.atmos/atlantis/seed/atlantis.yaml` and
commits that file at the root of the Gitea repository. You can skip local
generation entirely. The demo ignores any existing `./atlantis.yaml`.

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

## Clean Up

Run this even if you skip approval. It removes the local repository, buckets,
Terraform state and demo network.

```shell
atmos atlantis down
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
a private test image with signed S3 reads. The pinned 1.235.1 image lacks
this feature, so the tests report that limitation. The walkthrough runs without them.

| When | Command |
|------|---------|
| After `up` | `atmos atlantis test floci --phase empty` |
| After `validate` | `atmos atlantis test floci --phase planned` |
| After `approve`, before `down` | `atmos atlantis test floci --phase applied` |

Each check verifies that QA has no buckets. The applied check also reads the
demo state, requests a second plan in Gitea and verifies that the plan reports
no changes and the state lineage stays the same. It never applies a plan.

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

Generate `atlantis.yaml` with Atmos alone. Only the demo stack has the `atlantis: "true"` label.

```shell
cd examples/atlantis

# Generate both projects
atmos atlantis generate repo-config

# Select only demo-hello
atmos atlantis generate repo-config --label=atlantis:true
```

### Run a local pull request

For the full walkthrough, use an Atmos source checkout with Go, Docker running
Linux containers, Git, curl, OpenSSL, shasum and base64. Setup builds Atmos
and downloads the images and AWS provider. The local stack runs on a private network.

```shell
atmos atlantis setup
atmos atlantis up
atmos atlantis open
```

The `open` command opens the [Gitea repository](http://127.0.0.1:3002/author/hello)
and [Atlantis dashboard](http://127.0.0.1:4141) in your default browser and returns.
Use `--headless` to check both URLs without launching a browser.

Open a pull request and watch [the plan in Gitea](http://127.0.0.1:3002/author/hello/pulls/1).

```shell
atmos atlantis validate
```

Review the demo change, planned output and saved plan digest. To apply that plan,
replace `REVIEWED_SHA` with the full Git revision printed by `validate`.

```shell
atmos atlantis approve --revision=REVIEWED_SHA
```

Expect `Reviewed locally (demo)` and no changes on the second plan.
QA stays untouched.

## Clean Up

Run this even if you skip approval. It removes the local repository, buckets,
Terraform state and private network.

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
| `offline.tfrc` | Installs the AWS provider from the local mirror |
| `scripts/atlantis.star` | Runs the pull request, review and cleanup steps |

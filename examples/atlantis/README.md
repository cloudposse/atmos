---
title: Atlantis
tags: [Automation]
cast:
  file: /casts/examples/atlantis/repo-config.cast
  title: Review and apply a saved Atlantis plan in local Gitea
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

Copy the contents of `examples/atlantis/` into the root of a standalone Git repository. Atlantis looks for `atlantis.yaml` there. Put Atmos on the runner's `PATH`. The quickest way to run this example is to put Terraform on `PATH` too. If your project pins Terraform in `dependencies.tools`, Atmos can install it according to the project's toolchain policy. Configure the Atlantis server to allow this repository's custom workflow and approval requirement. [Atmos toolchain configuration](https://atmos.tools/cli/configuration/toolchain) · [Atlantis repository configuration](https://www.runatlantis.io/docs/repo-level-atlantis-yaml.html) · [Server-side repository configuration](https://www.runatlantis.io/docs/server-side-repo-config.html)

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

## Test a pull request locally

Use this checkout’s Atmos binary on your PATH. Atmos 1.235.0 predates the built-in project defaults.
The lab uses Docker Compose v2 or later, Go from the repository’s go.mod, Git, OpenSSL and base64.
Run from examples/atlantis in an Atmos source checkout. Setup needs network access to download
Gitea 28.3, Atlantis v0.37.1 (including Terraform 1.13.5) and Go dependencies for the Linux Atmos build.

```shell
atmos lab setup
```

Disconnect external networking after setup. The remaining commands use the Docker daemon and an
internal bridge on 10.243.125.0/28. If that subnet is in use, choose a free range in compose.yaml
and change both occurrences of Atlantis’s address. Leave existing networks alone.

```shell
atmos lab up
atmos lab status
atmos lab validate
```

The lab creates a disposable Gitea repository, author, reviewer and bot. Only gitea/author/hello
may run custom workflows. The server receives signed pull request and issue comment events.
The seed is a fresh Git root with both generated projects and local backends under /state.
A project-specific Docker volume keeps state private to the non-root Atlantis UID (mode 0700).
The lab initializes ownership before registering the webhook and reads state through Atlantis.
Run `atmos lab test-permissions` while the lab is up to check access with two Linux UIDs.
Validation changes only the demo greeting. Inspect the planned output, revision and SHA-256 digest.
If the change is correct, substitute the printed full SHA below.

```shell
atmos lab approve --revision=REVIEWED_SHA
atmos lab logs
atmos lab down
```

Approval holds the lifecycle lock through the apply result. A concurrent approval fails immediately.
Each lab accepts one approval attempt. If it is interrupted, inspect the PR and logs, then run
`atmos lab down` and start fresh. Only bot comments newer than the apply request count as feedback.

To test concurrency on a fresh validated PR, review the plan and substitute
`atmos lab test-approval --revision=REVIEWED_SHA` for the approval command above.
This **applies the plan**. Two approvals race, then a third tries again. The test checks that
only one request reached Gitea and that Atlantis responded after it.

Approval checks the checkout, changed files and saved plan again, submits a Gitea review at that
commit and comments `atlantis apply -p demo-hello`. Expect `Reviewed locally (demo)` in demo state
and no QA state. State survives checkout changes until teardown. Always run `atmos lab down`
after failures too. It removes this run’s containers, network, credentials, seed and state.
Startup and teardown share a lock. A queued teardown skips a replacement project. Run
`atmos lab test-lifecycle` to exercise that interleaving without Docker.
Keep the ignored ../../.context/atlantis-lab directory private. Never publish container inspection output.

To try another configuration, change stack settings, run `atmos atlantis generate repo-config`,
inspect both workflows and repeat up, validate, approve and down. The test expects the original
project names and demo greeting. If plan feedback times out, check `atmos lab status` and
`atmos lab logs` for the opened event and project check. Use the internal Gitea hostname for
API requests so clone URLs match the exact repository allowlist.

### Refresh the terminal recording

After setup, set `ATLANTIS_RECORD=true` in your terminal and run the four lab commands
`up`, `validate`, `approve --revision=REVIEWED_SHA` and `down` as above. Review the actual
plan before approving it. This opt-in mode saves the printed summaries in
`.context/atlantis-recording`. Starting another recording clears the previous summaries.
Unset the variable after teardown.

From `demo/casts`, with your source build of Atmos on PATH, run

```shell
atmos casts generate examples atlantis repo-config
atmos casts validate examples atlantis repo-config
```

Generation reruns the quick walkthrough in a fresh fixture and replays the four captured
summaries without repeating the apply. Bulk validation checks the saved recording offline.

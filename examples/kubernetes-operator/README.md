---
title: Reviewed Terraform applies with the Kubernetes operator
tags: [Kubernetes, Terraform, GitOps]
cast:
  file: /casts/examples/kubernetes-operator/reviewed-apply.cast
  title: Preview a pull request and apply its reviewed Terraform change
related_docs:
  - label: Operator installation and components
    url: /kubernetes/operator
  - label: Terraform planfile storage
    url: /ci/planfile-storage
---

An application team proposes a change to a message in an Atmos stack. A planner Pod previews the pull request and uploads the Terraform plan to S3 using [Atmos planfile storage](https://atmos.tools/ci/planfile-storage). After a reviewer approves the PR and it merges, a separate runner Pod reconciles the merged branch and writes the Terraform output to a Kubernetes Secret. The example uses Terraform's built-in `terraform_data` resource and stores state in Kubernetes.

To reproduce the recording on your laptop with disposable K3s, Gitea, and S3 emulators, follow the Kubernetes operator walkthrough in `demo/casts/README.md` in your Atmos checkout. To run the example against your own cluster and Git host, follow the steps below.

## Prepare the source and cluster

Use a disposable Kubernetes cluster, the Atmos CLI, and an existing S3 planfile bucket. Use a dedicated `operator-demo` namespace for this example. The included role grants the demo runner access to Terraform state and locking in that namespace.

1. Copy this example to the **root** of a Git repository with a `main` branch. Use a repository the cluster can clone. The example assumes anonymous read access. For a private HTTPS repository, set `AtmosRepository.spec.secretRef.name` to a `kubernetes.io/basic-auth` Secret in the same namespace. Give each runner service account permission to get that Secret. The controller also needs that permission when polling a branch.
2. Set `spec.url` in `components/kubernetes/source/repository.yaml` to your repository's clone URL. Set the S3 bucket and region under `components.terraform.planfiles.stores.reviews` in `atmos.yaml`. Commit these files to `main`.
3. Use a shell with `KUBECONFIG` unset and select the disposable cluster as the current context in your default kubeconfig. Run setup and cleanup in that same shell. From the repository root, install the plugin and its matching controller and runner image.

```shell
atmos plugin install oci://ghcr.io/cloudposse/atmos/plugins/operator --as operator --version 0.1.0
atmos kubernetes apply namespace -s demo
atmos operator install
atmos kubernetes apply access -s demo
atmos kubernetes apply source -s demo
atmos kubernetes apply delivery -s demo
```

Configure workload credentials for the `demo-runner` service account so its Pods can read and write planfiles in your bucket. The example shares this account between preview and apply. A production setup can give write access to the planner and read access to the deploy runner.

## Review a change

Configure the GitHub Actions template in `operator/github/plan.yaml.in` for repository
`source`, stack `demo`, component `message` and service account `demo-runner` in
`operator-demo`. Require **Reviewed plan available** and approval of the latest push.
This is a one-time setup for a trusted CI runner with access to your cluster.

Change `vars.message` in `stacks/demo.yaml`, push the feature branch and open a PR.
CI attaches the proposed change to the PR and the planner saves its receipt in the
namespace. To read the resource and output changes from your own checkout, run:

```shell
atmos operator plan source HEAD demo message
```

On an interactive terminal, `atmos operator plan` also prompts for the preview operation
and its target. The planner reads the pushed commit at HEAD. Review the plan in the PR
and merge through your Git host.

## Check the deployment

The controller watches the merged branch, verifies its fresh plan against the reviewed
receipt and stored artifact, and writes the applied message to the `demo-outputs` Secret.
Read the component status with:

```shell
atmos operator get message --status
```

`Applied` means the deployment finished. `PlanMismatch` means the current plan needs
a fresh review. Use `atmos operator get message` for the revision and plan identifier.

## Inspect and retry the deployment

```shell
atmos operator logs --tail 20
atmos operator reconcile message
atmos operator logs --tail 4 -f
atmos operator get message
```

Reconcile requests a fresh run with `approvePlan: reviewed`. The controller uses the revision currently resolved for `main`. If the branch advances, the runner plans the newer commit and checks that plan against its review receipt. In this recording, `main` stays at the merged commit and Terraform sees the resource it already created. The new plan differs from the reviewed creation plan, so the component reports `PlanMismatch`. Its deployed output stays intact. Controller log lines identify the namespace, Pod and container. Follow reads every controller replica and attaches to replacements during rollouts until Ctrl+C. Use `--tail 0 -f` for new output only.

## Clean up

Keep the operator, its credentials, and Terraform state available while the component's destroy finalizer runs. If GitOps manages the delivery manifests, remove them from Git and wait for pruning to finish. Confirm that `message` has disappeared from `atmos operator get`. For a manually installed delivery, run `atmos operator delete message` and wait for it to finish.

Once the component is gone, remove the installation and demo namespace.

```shell
atmos operator uninstall
atmos kubernetes delete namespace -s demo
```

This removes the entire demo namespace. Shared operator CRDs and the external S3 bucket remain. Use the bucket's retention policy for saved plans.

## Choose an operator installation

A single installation needs one package entry. The caller's Atmos identity belongs under
`config` beside the Kubernetes namespace.

```yaml
plugins:
  packages:
    operator:
      source: oci://ghcr.io/cloudposse/atmos/plugins/operator
      version: "0.1.0"
      config:
        identity: platform
        namespace: team-a
```

Run `atmos operator logs` to read this controller. To target a second
installation on the same cluster, add this sibling under `plugins.packages` in the same
file and run `atmos plugin install` to install the declared aliases.

```yaml
    operator-bar:
      source: oci://ghcr.io/cloudposse/atmos/plugins/operator
      version: "0.1.0"
      config:
        identity: platform
        namespace: team-b
```

```shell
atmos operator logs --instance operator-bar --tail 20
atmos operator plan message --instance operator-bar
atmos operator reconcile message --instance operator-bar
```

Use the `context` and `kubeconfig` settings when the cluster differs from the current
kubeconfig context. Explicit flags take precedence. With an explicit Atmos identity,
the kubeconfig must use an Atmos EKS, AKS or GKE token command. The token command uses the calling Atmos executable. Grant any additional environment
required by your credential provider explicitly through `command_environment`. Runner Pods use Kubernetes service
accounts. Set `planner_service_account` to choose the account for revision previews.

Projects using Atmos profiles can place the same flat package settings in
`profiles/payments/atmos.yaml` and `profiles/platform/atmos.yaml`. On a terminal,
operations prompt for missing required inputs. Bare logs already has a complete scope.

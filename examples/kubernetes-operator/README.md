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
3. From the repository root, run the following with the disposable cluster selected in your default kubeconfig. For a separate kubeconfig, pass its path with the operator’s `--kubeconfig` flag. The plugin selects its matching controller and runner image.

```shell
atmos plugin install oci://ghcr.io/cloudposse/atmos/plugins/operator --as operator --version 0.1.0
atmos kubernetes apply namespace -s demo
atmos operator install -n operator-demo
atmos kubernetes apply access -s demo
atmos kubernetes apply source -s demo
```

Configure workload credentials for the `demo-runner` service account so its Pods can read and write planfiles in your bucket. The example shares this account between preview and apply. A production setup can give write access to the planner and read access to the deploy runner.

## Review a change

On a feature branch, edit `vars.message` for the Terraform component in `stacks/demo.yaml`, commit, push and open a pull request. Run the planner against that branch's full commit SHA. This command runs on a trusted CI runner or a workstation with access to the demo namespace.

```shell
PR_HEAD_SHA=$(git rev-parse HEAD)
atmos operator branch-plan --summary-file preview.md -n operator-demo --service-account demo-runner source "$PR_HEAD_SHA" demo message
```

The command prints a plan ID and writes the human-readable preview to `preview.md`. Attach the preview to the PR for the reviewer. The planner also writes a receipt to Kubernetes and uploads the saved Terraform plan under `demo/message/` in the configured bucket. For GitHub Actions, copy the workflow template from `operator/github/branch-plan.yaml.in` in your Atmos checkout and configure it for the demo repository, stack, and runner service account. Require the plan check and approval of the latest commit in your branch rules.

## Apply the reviewed change

After approval and merge, apply the delivery resources once. Argo CD or Flux can own these same manifests in a GitOps installation. The controller watches `main`, compares its fresh plan to the receipt and the stored artifact, and applies the verified fresh plan.

```shell
atmos kubernetes apply delivery -s demo
kubectl -n operator-demo wait atmoscomponent/message --for=condition=Ready --timeout=2m
atmos operator get message -n operator-demo
kubectl -n operator-demo get secret demo-outputs -o go-template='{{index .data "message" | base64decode}}{{"\n"}}'
```

Look for `Applied`, the merged source revision and the plan ID. The Secret contains the message from the reviewed stack. A fresh plan without a matching receipt reports `PlanMismatch`. A corrupt or unavailable stored artifact fails the run.

## Clean up

Remove the delivery manifests from GitOps first if a GitOps controller manages them. Keep the operator, its credentials, and Terraform state available until the component's destroy finalizer finishes.

```shell
atmos operator delete message -n operator-demo
atmos operator uninstall -n operator-demo
atmos kubernetes delete namespace -s demo
```

This removes the entire demo namespace. Shared operator CRDs and the external S3 bucket remain. Use the bucket's retention policy for saved plans.

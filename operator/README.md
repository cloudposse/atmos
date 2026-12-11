# Atmos operator

The Atmos operator reconciles components from an Atmos stack at a Git revision. Declare an `AtmosRepository` for the source, an `AtmosComponent` for each component you want to run, and an `AtmosStack` to report their combined readiness. Components can depend on other component kinds in the Atmos dependency graph. Argo CD or Flux can wait for the resulting status before releasing a workload.

See how one controller schedules independent runs and how a Helm runner waits for Terraform in the [runner Pod diagram](../website/docs/intro/kubernetes.mdx#how-component-runs-scale).

Try the [reviewed Terraform example](../examples/kubernetes-operator) to preview a PR, retain its plan in S3 and read the applied output from Kubernetes.

## Component kinds

| Stack component kind | Preview | Apply | Teardown |
| --- | --- | --- | --- |
| `terraform` | Terraform plan | Deploy the verified saved plan | Destroy |
| `kubernetes` (manifests and Kustomize) | Diff | Apply | Delete |
| `helm` | Diff | Apply | Delete |
| `helmfile` | Diff | Apply | Destroy |
| `packer` | — | Build | — |
| `ansible` | — | Run playbook | — |
| `container`, `emulator` | — | Up | Down |
| `aws/cloudformation` | — | Deploy | Delete |

Set `spec.kind` to the component's key under `components` in the stack. For example, a component with `spec.kind: kubernetes` can depend on a `terraform` component through `dependencies.components` in the stack. Use distinct Kubernetes object names. Stack readiness includes all declared members.

Use `approvePlan: auto` for kinds without a reviewable preview. The API rejects a plan-only run for those kinds and rejects a destroy finalizer for Packer or Ansible. For Kubernetes, Helm and Helmfile, reviewed approval compares the native preview before invoking the native apply operation.

For Helm, the operator previews a server-side install or upgrade, including the release revision and chart hooks. Helm checks the final rendered manifests against the reviewed digest before mutating the release. A reviewed first install that would install files from the chart’s `crds/` directory requires separately managed CRDs and a release policy that skips CRD installation. An upgrade requires a deployed release as its review baseline. Explicit auto approval uses Helm’s normal install and upgrade behavior.

Setting a Helm component’s `metadata.enabled` to `false` in its Atmos stack reports `Skipped` and leaves any installed release in place. Its `Ready` condition stays false. Deleting an `AtmosComponent` with `destroyResourcesOnDeletion: true` uses the last deployed checkout to uninstall the release.

Only Terraform has an executable saved plan and supports planfile storage and `writeOutputsToSecret`. Provide the target-specific tooling and credentials in the runner image and service account. Container and emulator lifecycles need a persistent, reachable container runtime. For Kubernetes, Helm and CloudFormation, choose the direct deployment target. Git delivery targets are operated by the existing Atmos CLI GitOps workflow.

## Install and upgrade

Install the operator plugin in the Atmos project you use to administer the cluster. Commit the package declaration and lockfile so teammates and CI can restore the same version with `atmos plugin install --frozen`. Choose an existing tenant namespace.

```sh
atmos plugin install oci://ghcr.io/cloudposse/atmos/plugins/operator --as operator --version 0.1.0
atmos operator install -n platform --context management
atmos operator install -n platform --context management --diff
atmos operator install -n platform --context management --upgrade
```

A plain install reports the installed operator version if the Deployment exists. An upgrade applies the manifests and waits for rollout. A diff previews the bundled manifests against the cluster using server-side dry run. Its exit codes are 0 for no changes, 1 for differences and 2 for comparison errors.

The plugin selects the controller image for its release. Each runner uses that same image, which bundles the Atmos executable built at the controller revision. Use `--image` to select a compatible image from a private registry.

Configure a namespace, kubeconfig, context and caller identity under `plugins.packages.operator.config`. `atmos plugin run operator -- logs` reads the default installation. Use `--instance operator-bar` to select a sibling alias of the same plugin release. The [two-namespace example](../examples/kubernetes-operator/README.md#choose-an-operator-installation) shows both flat package settings and sibling aliases. Without these settings the CLI uses your default kubeconfig. Use `--kubeconfig` for a different file and `--context` to select a context. Relative paths resolve from the directory where you run Atmos. To use a `KUBECONFIG` path list or variables needed by an exec credential helper, grant those names in the operator package’s `command_environment` list. The installer creates three shared CRDs and a controller-runtime Deployment with namespaced RBAC. The controller watches the resources and their runner Pods. Each runner uses the component's service account, checks out an immutable commit and executes Atmos against the repository configuration. For Terraform components, use a shared, locking Terraform backend so a subsequent Pod can read state.

For private HTTPS sources, set `AtmosRepository.spec.secretRef.name` to a namespace-local `kubernetes.io/basic-auth` Secret. Grant each runner service account `get` on that named Secret. Grant the controller the same permission if it polls a branch. Use a read-only Git token as the password.

## Restrict a stack to a runner namespace

The [namespace policy overlay](demo/namespace-policy/kustomization.yaml) mounts a platform-owned Atmos policy on the controller. It denies runner Pods for the `payments-prod` stack in any other namespace. Set `namespace` and pin the controller image with Kustomize's `images` field. The overlay uses the same image for runner Pods. Manage this installation through the overlay so upgrades retain the policy. Restrict write access to its Deployment and policy ConfigMap.

The controller evaluates the [example policy](demo/namespace-policy/policy.yaml) before scheduling previews, applies, and teardown. A denied component reports `Ready=False` and `PolicyDenied` with the rule name and reason for the current revision. See the [operator policy input fields](../website/docs/policies/admission.mdx#restrict-an-operator-run-to-a-namespace).

## Review on the pull request

Register an AtmosRepository in the tenant namespace. Install this Atmos CLI and GitHub CLI on a trusted CI runner with access to that namespace. Configure the repository, stack, component and service account in the [GitHub workflow](github/plan.yaml.in). Require the **Reviewed plan available** check and approval of the latest changes on the branch Argo tracks.

```sh
atmos operator plan -n platform --service-account atmos-planner platform "$PR_HEAD_SHA" prod networking
```

The CLI creates a temporary plan-only component. It returns the plan ID on stdout, writes the human-readable preview to the file selected with `--summary-file` or a granted `GITHUB_STEP_SUMMARY`, and stores an immutable digest in a ConfigMap. The workflow posts the plan to the PR. Large plans link to the job summary.

Use `--kind kubernetes`, `--kind helm`, or `--kind helmfile` to preview those components. The default kind is `terraform`.

The Terraform digest covers the repository URL, full Git tree, component, stack and Terraform JSON plan, excluding its top-level execution timestamp. A merge or squash with the reviewed tree and plan can proceed. A changed tree or plan requires another preview. Protect receipt creation and the delivery branch. The branch's merge policy supplies the approval. Treat preview logs as infrastructure data.

The CI identity needs create/get/delete on AtmosComponent previews, read access to Pod logs, and create/get on receipt ConfigMaps. Give the planner service account infrastructure read and backend planning permissions. The deploy service account needs infrastructure write access, access to its backend, get on receipts, and list on AtmosComponents when dependencies are declared. Restrict which identities may choose runner service accounts and approval policies. Run previews only for trusted source code, including Terraform provisioners and Atmos hooks.

## Gate an Argo CD sync

The [Argo CD Kustomize overlay](argocd/kustomization.yaml) installs the pinned controllers and the Atmos health check together. For an existing Argo CD installation, add the [health customization](argocd/health.yaml) to its `argocd-cm`. Enable Kustomize revision annotations as in the [Application](argocd/application.yaml.in). Put the AtmosRepository in wave -2, AtmosComponents in wave -1, and dependent application resources in later waves. Runner identities, backend access, and output Secrets must already exist.

Set `spec.approvePlan: reviewed`. Argo stamps its delivery SHA into `atmos.tools/sync-revision`. For a separate infrastructure repository, pin its full SHA in `spec.revision`. Health requires the current generation, delivery SHA and source SHA. A missing or mismatched review fails that sync and keeps later waves at their previous revision. Argo self-heal can stay enabled.

For Terraform, after merge the runner checks the fresh plan against the receipt and runs `atmos terraform deploy --planfile` with that binary plan. Set `AtmosRepository.spec.planfileStore` to a named shared store from `components.terraform.planfiles.stores` to retain the reviewed binary. The planner uploads the bundle through `atmos terraform planfile upload`, keyed by Git tree so a merge commit can retrieve it. The deploy runner downloads it and checks both the stored and fresh plan against the receipt. An unavailable artifact or failed comparison blocks apply. Grant the planner write and the deploy runner read access to the store. With this setting omitted, the binary stays in the Pod and the immutable review digest persists in the cluster. A new operator version that changes the digest format requires a fresh preview.

## Reconciliation and operation

- Components without a pinned or Argo-stamped revision follow `AtmosRepository.spec.ref`. Choose a branch, tag, semver constraint, or exact commit. The controller polls at `spec.interval` (minimum five seconds) with jitter and backs off on failure. A failed poll or expired `spec.stalenessThreshold` holds new runs. The default threshold is twice the polling interval.
- A manual or branch preview can run before its producers are ready. For an approved apply, the runner resolves dependencies from the checked-out Atmos graph and waits for each required producer in the same repository and namespace to report Applied for the current source and delivery revision. Put producers in the same or an earlier Argo wave. AtmosStack reports aggregate readiness.
- An empty approval holds a pending plan. Set `approvePlan` to its ID for an explicit approval or use `auto` for unattended apply. When committing an explicit ID, pin the source to the reviewed SHA so editing the delivery manifest preserves the reviewed source tree.
- `spec.driftDetectionInterval` schedules a new plan under the selected approval policy. `spec.suspend` pauses new runs. Use `atmos operator suspend --stack NAME` or `resume --stack NAME` to control all new runs in a stack.
- Before releasing an apply-capable Pod, the controller rereads the Component from Kubernetes and checks its generation and sync revision. When that check detects a withdrawn approval, the controller cancels the gated run. Cancellation marks the still-gated Pod using a resource-version precondition, then records its UID in Component status before deleting it. Kubernetes updates the Component and Pod separately, so an edit after the final Component read can race gate release. For a strict stop, wait for `status.cancelledDeployUID` to match the UID of that Pod. This confirms that its scheduling gate was still in place when cancellation won. Once the gate has been released, treat the run as potentially applied.
- `writeOutputsToSecret.name` writes JSON-encoded Terraform outputs into a dedicated, precreated Secret. Grant the runner patch access. With `destroyResourcesOnDeletion: true`, the operator destroys the last known applied checkout and each checkout where a deployment started with an unconfirmed outcome. After a failed destroy, the controller keeps the Pod logs available for 30 seconds and retries on the next reconciliation. It keeps the finalizer until destroy succeeds for every retained checkout. For Terraform and OpenTofu, the runner also reads the backend state to confirm that no managed instances remain. A failed state read or a surviving instance keeps teardown pending, including when an Atmos error policy ignores the destroy failure.
- Use `atmos operator get [NAME]`, `plan NAME`, `reconcile NAME`, `approve NAME [--plan ID]`, `suspend NAME`, `resume NAME`, and `delete NAME` for direct operation. Component commands also accept `stack/component` when it identifies one resource in the namespace. Commit managed spec changes to Git when using Argo self-heal.
- Remove components that require teardown before `atmos operator uninstall -n platform`. Uninstall removes the namespaced installation resources and preserves the shared CRDs.

For AWS runners, set the repository's Atmos identity to kind `aws/irsa`. It reads the projected token from `AWS_WEB_IDENTITY_TOKEN_FILE` and the role ARN from `AWS_ROLE_ARN`. You can override these with `principal.token_file` and `principal.assume_role`. Set `principal.audience` to require a specific projected token audience. STS session name and duration use `principal.session_name` and `principal.duration`. The identity exchanges the token directly with STS and fails when the projected token is missing.

## Atmos Pro workspace and runner logs

Set the workspace ID in the source repository's `atmos.yaml` for Atmos commands running in a supported Pro environment:

```yaml
settings:
  pro:
    workspace_id: "your-workspace-id"
```

GitHub Actions authenticates to that workspace through GitHub OIDC. Kubernetes runner Pods use their Kubernetes service account. The operator currently keeps runner output in Pod logs and copies preview output into the branch planner's job summary. Streaming Pod logs to Atmos Pro requires service support for Kubernetes identities and log ingestion.

Controller log lines identify the namespace, Pod and container. Follow reads every controller replica and attaches to replacements during rollouts until Ctrl+C. Use `--tail 0 -f` for new output only.

```shell
atmos operator logs -n platform --tail 20 -f
atmos operator exec example -n platform -- atmos version
atmos operator shell example -n platform
atmos operator reconcile example -n platform
```

Exec and shell require a live runner and the caller's `pods/exec` permission. Shell requires a terminal and `/bin/sh`. Reconcile starts a fresh run under the current approval policy. To clear approval and request a registered component's plan, use `atmos operator plan example -n platform`.

## Run the K3s acceptance test

From the repository root, run the Starlark scenario with Docker running and Go, Git, kubectl, curl, OpenSSL, gzip and the AWS CLI installed. The scenarios deploy their fixtures through the [acceptance-test Atmos stack](tests/bootstrap/stacks/test.yaml) using `atmos kubernetes apply`. They use kubectl for independent observations such as rollout status and Pod logs, and to simulate external changes such as a version label edited before an upgrade.

```sh
go run . ./operator/tests/e2e.star
```

This uses the checkout’s Atmos CLI for the host-side assertions, builds the same revision into the runner image, and imports it into an isolated K3s cluster. It mounts the namespace policy, checks that a denied branch plan creates no runner Pod, verifies projected-token authentication against Floci STS, provisions local Gitea and Floci S3 planfile storage, opens a PR, generates its plan, records a second user's approval and merges. Argo then applies a dependent pair of components. The test checks the SSM parameter and output Secret, then confirms that an unreviewed commit fails its sync. It checks that a corrupt S3 archive fails the storage integrity check and a valid older archive fails the reviewed-plan comparison. Restoring the reviewed artifact allows apply. It disables a deployed Helm component in Git, verifies the release stays live, then deletes the component and checks that the operator uninstalls the release from its last applied checkout. It also exercises branch polling, CLI approval, stack suspension, destroy, and uninstall. The harness removes its disposable containers and keeps the plan and test diagnostics under `.context/`. Initial setup downloads images, Terraform's AWS provider and Argo CD manifests.

## Run the Flux acceptance test

From the repository root, run the Flux scenario with the same prerequisites.

```sh
go run . ./operator/tests/flux.star
```

The test starts K3s, Gitea and Floci as ephemeral Atmos emulators in a unique stack. Opening a pull request triggers a Gitea Actions job in K3s. Its namespaced service account runs the branch planner and the job posts the Terraform plan on the PR. The test waits for a successful job and a plan comment for the PR head before a second user approves and the author merges. A separate delivery repository pins the merged infrastructure SHA in each `AtmosComponent.spec.revision` and contains a dependent web Deployment.

Flux watches the delivery repository through a `GitRepository`. The [two Kustomizations](flux/kustomizations.yaml) use the same source. The infrastructure health check requires an applied component at the specified source revision and current generation. The workload depends on that infrastructure Kustomization.

The test stack also includes a native Kubernetes component that depends on a Terraform component and applies a ConfigMap. The test runs a Kubernetes branch preview for each proposal, checks that preview leaves the live ConfigMap untouched, and compares the reviewed ID with the applied ID. The scenario changes Terraform and requests a new web release without a review, then submits and merges a reviewed replacement. At each stage it checks the Flux revision, operator condition, Terraform output and the HTTP response from the workload. It saves those observations in `reviewed.json`, `unreviewed.json` and `recovered.json` under the `.context/operator-flux-…` directory printed at startup. Teardown removes the emulators.

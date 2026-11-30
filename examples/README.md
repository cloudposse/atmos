# Examples

> [!TIP]
> ### You can try `atmos` directly in your browser using GitHub Codespaces!
>
> [![Open in GitHub Codespaces](https://github.com/codespaces/badge.svg)](https://github.com/codespaces/new?hide_repo_select=true&ref=main&repo=cloudposse/atmos&skip_quickstart=true)
>
> <i>Already start one? Find it [here](https://github.com/codespaces).</i>
>

## Try it Locally

To play with these demos locally, start by [installing `atmos`](https://atmos.tools/install).

Initialize an example directly from GitHub, then follow its README:

```shell
atmos init github.com/cloudposse/atmos//examples/quick-start-simple
cd quick-start-simple
atmos list stacks
```

Replace `quick-start-simple` with another [example directory](https://github.com/cloudposse/atmos/tree/main/examples).
The `//` separates the repository from the directory. No scaffold configuration is required.
`atmos init examples/quick-start-simple` uses `init.repository`, which defaults to the official repository at `main`;
use `--ref` to select another revision or a second positional argument to choose the target directory.
Atmos displays the example's README after copying. Some examples require additional tools or
credentials, as described in their README.

Some examples include a `docs/` directory alongside their README with short guides for optional tasks,
such as [starting Backstage with prebuilt images](backstage/docs/prebuilt-images.md) or
[layering configuration profiles](config-profiles/docs/layering-profiles.md).

## Demos

We designed the demos to be basic examples showcasing functionality. Expect some redundancies and overlap since we reuse examples to demonstrate specific behaviors. Each demo focuses on one area to reduce complexity and make it easier to grasp the concepts.

Think of each demo folder as representing an example of a standalone repository. To make it easier, we put all the demos in one place.

```shell
1.  ├── demo-stacks/              # Kickstart your journey by exploring stack configurations and their structure.
2.  ├── demo-library/             # Explore a reusable component library designed for seamless vendoring.
3.  ├── demo-vendoring/           # Learn how to use vendoring to download and integrate remote dependencies from the `demo-library`.
4.  ├── demo-opa/                 # Validate stack configurations with OPA policies.
5.  ├── emulator-aws/             # Provision AWS resources against a local AWS emulator using Atmos and Terraform.
6.  ├── helm/                     # Deploy a local chart with native Helm components.
7.  ├── demo-helmfile/            # Deploy NGINX on a local lightweight Kubernetes cluster (k3s, via the native emulator) using Helm.
8.  ├── custom-commands/          # Learn how to extend Atmos with your own custom CLI commands.
9.  ├── demo-component-versions/  # Discover how to manage and use multiple versions of components effectively.
10. ├── demo-context/             # Simplify resource naming and tagging with our Terraform context provider.
11. ├── demo-workflows/           # Automate repetitive tasks with streamlined workflows.
12. ├── container-sandbox/        # Run workflow shell steps inside a shared container sandbox.
13. ├── secrets-masking/          # Configure custom patterns and literals for automatic secrets masking in output.
14. ├── stack-names/              # Demonstrate imperative stack naming with explicit 'name' field.
15. ├── remote-stack-imports/     # Import stack configurations from remote URLs (HTTP, Git, S3, GCS).
16. ├── gitops/                   # Manage Git repositories as Atmos artifacts for GitOps workflows.
17. └── backend-provisioning/     # Manage a Terraform state backend directly with `atmos terraform backend` (create/update/delete), against a local AWS emulator.
```

## Backstage Developer Portal

The [`backstage`](backstage/) example runs a local service catalog with Git and AWS
emulators. A Backstage template opens an infrastructure PR; after merge, Atmos
provisions an S3 bucket and registers its Git-backed service catalog entry.
No cloud credentials are required.

## Playground


## Quick Start (Simple)

The [`quick-start-simple`](quick-start-simple/) contains code for the [simple quick start](https://atmos.tools/quick-start/simple). This requires no special permissions and is the fastest way to grasp [atmos concepts](https://atmos.tools).

## Quick Start (Advanced)

The [`quick-start-advanced`](quick-start-advanced/) contains code for the [advanced quick start](https://atmos.tools/quick-start/advanced). It runs against a local AWS emulator and requires Atmos and a container runtime (Docker or Podman), without an AWS account or credentials.

## Tests

The [`tests/`](../tests/) folder includes a variety of patterns and configurations that we use for CI tests. They are not intended to serve as examples or best practices. We deliberately break some of them for testing purposes. These configurations implement every function of Atmos in some shape or form, but they are not necessarily exemplars of design.

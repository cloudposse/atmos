---
title: Backstage Developer Portal
tags: [Automation, Integrations]
cast:
  file: /casts/examples/backstage/service-catalog.cast
  title: Backstage service catalog with Atmos and Gitea
related_docs:
  - label: Container components
    url: /stacks/components/container
  - label: Git commands
    url: /cli/commands/git/usage
  - label: Embedded Starlark
    url: /steps/type/script
---

# Backstage with Atmos and local Git

Request an S3 bucket from a Backstage form and follow it from pull request to
service catalog. Atmos runs Backstage as a [container component](https://atmos.tools/stacks/components/container).
Gitea hosts the infrastructure repository and runs CI. Floci
provides a local S3 endpoint. No cloud account or GitHub token is required.

## Start the portal

Install Docker, Git, Terraform, and Atmos. Allow at least 4 GB of Docker
memory and several GB of disk space. The first container image build needs internet access and
takes several minutes. Ports 3000, 3001, 7007, and 4567 must be free.

```shell
atmos init examples/backstage
cd backstage
atmos backstage up
atmos backstage status
```

The [docs/](docs/) directory contains setup guides for this example. If your team publishes
portal and runner images, see [Start Backstage with prebuilt images](docs/prebuilt-images.md).

Once Backstage is healthy, run `atmos backstage open` or open
[Backstage](http://localhost:3000) and enter as a guest.

## Request a service

1. In Backstage, select **Create → Request a service with an S3 bucket**.
2. Enter a unique service name, such as `orders`, review the form, and select **Create**.
3. Follow the pull request link in the task output. Sign in to Gitea with
    username `atmos` and password `atmos`. Review the proposed Atmos stack and catalog entry.
4. Wait for the **plan** job to pass, then merge the pull request.
    The **deploy** job provisions the bucket and registers the service.
    Follow its progress in [Gitea Actions](http://localhost:3001/atmos/deployments/actions).
5. Open **Catalog → orders** in Backstage. The service links to its stack
    in Git and lists `orders-bucket` as a dependency.

For the job logs, see [Follow a service request through CI](catalog/techdocs/docs/inspect-a-run.md).
To run Terraform locally for a new service, see [Manual provisioning](catalog/techdocs/docs/manual-provisioning.md).

To explore stack configuration without provisioning a bucket, select
**Create → Inspect an Atmos stack** and compare `dev` with `prod`.

## Verify

Run `atmos backstage test` to check portal readiness, templates, catalog entries,
TechDocs, and stack configuration. For an end-to-end test, run
`atmos backstage test --provision`. It creates and merges its own PR, verifies the
bucket and catalog relationship, and leaves the service available for inspection.

## Clean up

Use `atmos backstage logs` to inspect the running portal. When you are finished,
run `atmos backstage down` from the example directory. This deletes the demo’s
local Git repository, buckets, CI state, and Terraform state. The next
`atmos backstage up` starts a fresh demo using the cached images.

## Guides

- [Customize the portal](docs/customize-the-portal.md)
- [Trace a service request to Git](docs/service-request-delivery.md)
- [Test a local Atmos change in the runner](docs/development-runner.md)
- [Inspect the Backstage test suites](docs/integration-tests.md)

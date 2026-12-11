# Follow a service request through CI

1. From the Backstage task output, open the service’s Gitea pull request.
2. In [Gitea Actions](http://localhost:3001/atmos/deployments/actions), open the
    run for the PR’s head commit. Expand **Validate and plan with Atmos** to
    review the proposed Terraform changes before merging.
3. After merge, open the run for the merge commit on `main`. Expand **Provision
    and register with Atmos** to see the apply result and catalog registration.
4. In Backstage, open the service under **Catalog** and follow its dependency
    to the bucket resource. Catalog ingestion can take a few seconds.

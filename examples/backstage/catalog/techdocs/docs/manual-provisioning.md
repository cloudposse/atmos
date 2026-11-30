# Provision a service manually

Use a new service for this walkthrough. CI stores Terraform state on the runner,
while manual commands store it in the managed Git clone. Applying the same
service through both paths gives each its own state for the same bucket.

1. Request a service and review its PR. Wait for the plan to finish.
2. Before merging, disable the **Atmos infrastructure** workflow in Gitea and
    stop the runner with `atmos container down backstage-runner -s local`.
3. Merge the PR. From the example directory, run the commands below with your
    service name. The plan and apply commands pull the merged stack from Gitea.

```shell
atmos backstage plan --service orders
atmos backstage apply --service orders
```

Open **Catalog → orders** to see the registered service and its bucket.
Before restoring CI for new requests, cancel any queued deploy for this merge.
Re-enable the workflow and run `atmos container up backstage-runner -s local`.

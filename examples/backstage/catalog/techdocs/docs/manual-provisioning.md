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

## Update a manually managed service

The local Terraform state owns this bucket for the rest of the walkthrough.
Keep the Gitea workflow disabled and the runner stopped. A change to the
service stack or the shared bucket component can select the service for CI,
where a separate state would plan to create the bucket again.

For later changes, review and merge the PR in Gitea, then repeat the manual
plan and apply above from the same example directory. For a shared component
change, repeat those commands for each affected manually managed service.

To return to CI, finish the walkthrough and reset the entire demo with
`atmos backstage down`. This deletes all demo services, buckets, repository
history, and state. Run `atmos backstage up` to start a fresh CI-managed demo.

# Trace a service request to Git

Follow a new service name through the files that create its pull request.

1. The [service form](../templates/request-service/template.yaml) passes the name to the
    [Backstage action](../backstage/request-service.ts), which creates the request branch.
2. In the task’s own workspace, [request.star](../scripts/request.star) calls the
    [infrastructure module](../scripts/modules/infrastructure.star). It generates an Atmos
    stack and a catalog entry using the [service scaffold](../scaffolds/service/).
3. The module publishes each generated file to the Git target. On a retry, it skips files
    already on the branch so the reviewer’s edits survive.
4. The action opens the Gitea pull request and returns its URL to the form. Follow the
    [plan and deploy jobs](../catalog/techdocs/docs/inspect-a-run.md) from there.

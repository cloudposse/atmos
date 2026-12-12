# Inspect the Backstage test suites

Run `atmos backstage test` for readiness, catalog entries and templates, TechDocs
content, dev/prod stack inheritance, and rejection of invalid input. A failed
check prints its buffered diagnostics. The assertions live in
[backstage_tests.star](../scripts/modules/backstage_tests.star).

With `atmos backstage test --provision`, a second group runs after the first
passes. It opens its own PR, waits for the plan, merges, and waits for deploy.
It checks the bucket at the S3 endpoint and the service-to-bucket dependency
in the catalog. Inspect the resulting `smoke-<commit>` service in Backstage or
the run logs in Gitea. The PR, service, and bucket stay available until reset.

# HCP Terraform migration source

This development package implements `migration.discovery` v1. Build the native executable from reviewed source in this directory with `go build -o "bin/$(go env GOOS)-$(go env GOARCH)/plugin" .` on macOS or Linux. Keep the package and executable outside untrusted checkouts. Use the Atmos build from the same revision. Review the binary digest independently before granting access.

See the [guided assessment](../../website/docs/migration/hcp-terraform.mdx) for trust configuration, selection, and transfer limits. The [Stack Adapter](../stack-adapter/README.md) reads local HCL independently.

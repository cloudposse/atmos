// Package terraform implements adoption of Terraform and OpenTofu deployments.
package terraform

import "github.com/cloudposse/atmos/pkg/migration"

const (
	Adapter          = "terraform"
	privateFile      = 0o600
	privateDirectory = 0o700
)

// Inventory adds selection and adoption operations to an assessment routed to this adapter.
type Inventory migration.Inventory

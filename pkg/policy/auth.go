package policy

import "github.com/cloudposse/atmos/pkg/policy/guard"

// AuthInput is the credential-free authentication admission contract.
type AuthInput = guard.AuthInput

// CredentialsInput describes the Atmos credential handoff.
type CredentialsInput = guard.CredentialsInput

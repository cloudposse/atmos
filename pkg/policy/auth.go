package policy

import "github.com/cloudposse/atmos/pkg/policy/guard"

// AuthInput is the credential-free authentication admission contract.
type AuthInput = guard.AuthInput

// AuthExecInput describes the canonical operation and the Atmos-managed credentials
// prepared for its subprocess. Identity and target are absent when unavailable.
type AuthExecInput struct {
	CommandPath []string          `json:"command_path"`
	Identity    string            `json:"identity,omitempty"`
	AWS         *AuthExecAWSInput `json:"aws,omitempty"`
}

// AuthExecAWSInput describes an AWS IAM Identity Center credential target.
type AuthExecAWSInput struct {
	AccountID     string `json:"account_id"`
	PermissionSet string `json:"permission_set"`
}

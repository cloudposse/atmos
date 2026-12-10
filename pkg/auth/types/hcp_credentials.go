package types

import (
	"context"
	"fmt"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
)

// HCPCredentials holds the result of a HashiCorp Cloud Platform service-principal login.
// The access token is never part of WhoamiInfo or the String form.
type HCPCredentials struct {
	ClientID       string     `json:"client_id"`
	AccessToken    string     `json:"access_token,omitempty"`
	OrganizationID string     `json:"organization_id,omitempty"`
	ProjectID      string     `json:"project_id,omitempty"`
	Expiration     *time.Time `json:"expiration,omitempty"`
}

// IsExpired reports missing credentials or an elapsed expiry.
func (c *HCPCredentials) IsExpired() bool {
	return c.ClientID == "" || (c.Expiration != nil && !time.Now().Before(*c.Expiration))
}

// GetExpiration returns the expiry of the access token.
func (c *HCPCredentials) GetExpiration() (*time.Time, error) { return c.Expiration, nil }

// BuildWhoamiInfo adds only the non-secret client ID.
func (c *HCPCredentials) BuildWhoamiInfo(info *WhoamiInfo) {
	if info != nil {
		info.Principal, info.Expiration = c.ClientID, c.Expiration
	}
}

// Validate cannot verify HCP permissions without a target API call.
func (c *HCPCredentials) Validate(context.Context) (*ValidationInfo, error) {
	return nil, errUtils.ErrNotImplemented
}

// String permits safe diagnostic formatting without exposing the token.
func (c *HCPCredentials) String() string {
	if c == nil {
		return "HCPCredentials(nil)"
	}
	return fmt.Sprintf("HCPCredentials{ClientID: %q}", c.ClientID)
}

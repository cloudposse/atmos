// Package hcp implements the HashiCorp Cloud Platform service-principal identity.
package hcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// DefaultTokenURL is the HCP token endpoint for the client-credentials grant.
	DefaultTokenURL = "https://auth.idp.hashicorp.com/oauth2/token"
	// Audience is the API audience of the access token.
	Audience = "https://api.hashicorp.cloud"

	// Variables that HCP clients read.
	envClientID       = "HCP_CLIENT_ID"
	envClientSecret   = "HCP_CLIENT_SECRET"
	envOrganizationID = "HCP_ORGANIZATION_ID"
	envProjectID      = "HCP_PROJECT_ID"

	requestTimeout = 30 * time.Second
)

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Identity is an HCP service principal. The secret is read from the environment variable that the
// spec names, so it is never written into a stack manifest.
type Identity struct {
	name, clientID, clientIDEnv, clientSecretEnv, organizationID, projectID, tokenURL string
	client                                                                            *http.Client
}

// NewIdentity creates a standalone hcp/service-principal identity.
func NewIdentity(identityName string, config *schema.Identity) (types.Identity, error) {
	defer perf.Track(nil, "hcpidentity.NewIdentity")()

	if config == nil || config.Kind != types.IdentityKindHCPServicePrincipal || config.Via != nil {
		return nil, errUtils.ErrInvalidIdentityConfig
	}
	identity := &Identity{name: identityName, tokenURL: DefaultTokenURL, client: &http.Client{Timeout: requestTimeout}}
	if err := identity.configure(config.Spec); err != nil {
		return nil, err
	}
	return identity, identity.Validate()
}

func (i *Identity) configure(spec map[string]any) error {
	fields := map[string]*string{
		"client_id": &i.clientID, "client_id_env": &i.clientIDEnv, "client_secret_env": &i.clientSecretEnv,
		"organization_id": &i.organizationID, "project_id": &i.projectID, "token_url": &i.tokenURL,
	}
	for key, value := range spec {
		target, ok := fields[key]
		if !ok {
			return fmt.Errorf("%w: unsupported hcp/service-principal spec field %q", errUtils.ErrInvalidIdentityConfig, key)
		}
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("%w: hcp/service-principal spec.%s must be a string", errUtils.ErrInvalidIdentityConfig, key)
		}
		*target = text
	}
	return nil
}

// Validate checks the spec without reading credentials.
func (i *Identity) Validate() error {
	if i.clientSecretEnv == "" || !environmentName.MatchString(i.clientSecretEnv) {
		return errUtils.Build(errUtils.ErrInvalidIdentityConfig).
			WithExplanation("An `hcp/service-principal` identity requires `spec.client_secret_env`, the name of the environment variable that holds the client secret.").Err()
	}
	if (i.clientID == "") == (i.clientIDEnv == "") {
		return errUtils.Build(errUtils.ErrInvalidIdentityConfig).
			WithExplanation("An `hcp/service-principal` identity requires exactly one of `spec.client_id` and `spec.client_id_env`.").Err()
	}
	if i.clientIDEnv != "" && !environmentName.MatchString(i.clientIDEnv) {
		return fmt.Errorf("%w: spec.client_id_env must name an environment variable", errUtils.ErrInvalidIdentityConfig)
	}
	if parsed, err := url.Parse(i.tokenURL); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("%w: spec.token_url must be an absolute URL", errUtils.ErrInvalidIdentityConfig)
	}
	return nil
}

// Kind returns the registered identity kind.
func (i *Identity) Kind() string { return types.IdentityKindHCPServicePrincipal }

// GetProviderName returns this standalone identity's chain root.
func (i *Identity) GetProviderName() (string, error) { return i.name, nil }

// SetRealm accepts the credential realm. The identity keeps no credentials of its own.
func (i *Identity) SetRealm(string) {}

// IsStandalone identifies an identity that needs no upstream provider.
func (i *Identity) IsStandalone() bool { return true }

// Authenticate delegates to standalone authentication.
func (i *Identity) Authenticate(ctx context.Context, _ types.ICredentials) (types.ICredentials, error) {
	return i.AuthenticateStandalone(ctx)
}

func (i *Identity) credentials() (id, secret string, err error) {
	id = i.clientID
	if i.clientIDEnv != "" {
		//nolint:forbidigo // The exact variable is selected by this identity's configuration.
		id = os.Getenv(i.clientIDEnv)
	}
	//nolint:forbidigo // The exact variable is selected by this identity's configuration.
	secret = os.Getenv(i.clientSecretEnv)
	if id == "" || secret == "" {
		return "", "", errUtils.Build(errUtils.ErrAuthenticationFailed).
			WithExplanationf("The client ID or the secret variable `%s` of identity `%s` is empty or unset.", i.clientSecretEnv, i.name).
			WithHint("Set the environment variables that the identity names before the run.").Err()
	}
	return id, secret, nil
}

// AuthenticateStandalone exchanges the client credentials for an access token, which proves them.
func (i *Identity) AuthenticateStandalone(ctx context.Context) (types.ICredentials, error) {
	defer perf.Track(nil, "hcpidentity.AuthenticateStandalone")()

	id, secret, err := i.credentials()
	if err != nil {
		return nil, err
	}
	iolib.RegisterSecret(secret)

	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {id}, "client_secret": {secret}, "audience": {Audience}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUtils.ErrAuthenticationFailed, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := i.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: HCP token request for identity %q: %w", errUtils.ErrAuthenticationFailed, i.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HCP token endpoint answered %s for identity %q", errUtils.ErrAuthenticationFailed, resp.Status, i.name)
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil || token.AccessToken == "" {
		return nil, fmt.Errorf("%w: HCP token endpoint returned no access token for identity %q", errUtils.ErrAuthenticationFailed, i.name)
	}
	iolib.RegisterSecret(token.AccessToken)
	creds := &types.HCPCredentials{ClientID: id, AccessToken: token.AccessToken, OrganizationID: i.organizationID, ProjectID: i.projectID}
	if token.ExpiresIn > 0 {
		expiry := time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
		creds.Expiration = &expiry
	}
	return creds, nil
}

// Environment returns no variables, because the secret stays in the variable the user set.
func (i *Identity) Environment() (map[string]string, error) { return map[string]string{}, nil }

// Paths returns no files.
func (i *Identity) Paths() ([]types.Path, error) { return []types.Path{}, nil }

// PrepareEnvironment adds the variables that HCP clients read: the client ID and secret, and the
// organization and project when the spec sets them. The secret is registered for masking.
func (i *Identity) PrepareEnvironment(_ context.Context, environ map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(environ)+4)
	for key, value := range environ {
		out[key] = value
	}
	id, secret, err := i.credentials()
	if err != nil {
		return nil, err
	}
	iolib.RegisterSecret(secret)
	out[envClientID], out[envClientSecret] = id, secret
	if i.organizationID != "" {
		out[envOrganizationID] = i.organizationID
	}
	if i.projectID != "" {
		out[envProjectID] = i.projectID
	}
	return out, nil
}

// PostAuthenticate leaves persistence to the shared auth manager.
func (i *Identity) PostAuthenticate(context.Context, *types.PostAuthenticateParams) error { return nil }

// Logout has nothing to remove: the identity keeps no files.
func (i *Identity) Logout(context.Context) error { return nil }

// CredentialsExist reports no identity-managed files.
func (i *Identity) CredentialsExist() (bool, error) { return false, nil }

// LoadCredentials reports no secondary credential storage.
func (i *Identity) LoadCredentials(context.Context) (types.ICredentials, error) { return nil, nil }

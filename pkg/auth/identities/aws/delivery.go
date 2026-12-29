package aws

import (
	"errors"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	awsCloud "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/schema"
)

// identityDelivery holds only the final session of an environment-delivered identity.
type identityDelivery struct {
	mu      sync.Mutex
	session *types.AWSCredentials
	region  string
}

func deliveryMode(name string, config *schema.Identity) (awsCloud.CredentialDelivery, error) {
	if config == nil {
		return awsCloud.DeliveryProfile, nil
	}
	return awsCloud.ResolveCredentialDelivery(name, config.Credentials)
}

// The AWS identities that support credentials.delivery report it through the shared capability.
var (
	_ types.SessionEnvironmentDeliverer = (*assumeRoleIdentity)(nil)
	_ types.SessionEnvironmentDeliverer = (*assumeRootIdentity)(nil)
	_ types.SessionEnvironmentDeliverer = (*permissionSetIdentity)(nil)
	_ types.SessionEnvironmentDeliverer = (*userIdentity)(nil)
)

// inEnvironment reports whether the configuration selects env delivery. Invalid values report false
// and are left to identity validation, which reports them with a dedicated error.
func (d *identityDelivery) inEnvironment(name string, config *schema.Identity) bool {
	mode, err := deliveryMode(name, config)
	return err == nil && mode == awsCloud.DeliveryEnv
}

// environment returns nil for identities using their existing profile environment.
func (d *identityDelivery) environment(name string, config *schema.Identity, environ map[string]string) (map[string]string, error) {
	mode, err := deliveryMode(name, config)
	if err != nil || mode == awsCloud.DeliveryProfile {
		return nil, err
	}
	d.mu.Lock()
	session, region := d.session, d.region
	d.mu.Unlock()
	return awsCloud.PrepareDeliveryEnvironment(environ, &awsCloud.DeliveryEnvironment{Profile: name, Mode: mode, Session: session, Region: region})
}

// identityEnvironment is the env-mode result of Environment(). As in profile mode, the identity's env
// settings apply last, but they cannot replace the session or reintroduce a shared profile.
// PrepareEnvironment does not apply identity env settings in either mode, so it uses environment().
func (d *identityDelivery) identityEnvironment(name string, config *schema.Identity) (map[string]string, error) {
	env, err := d.environment(name, config, nil)
	if err != nil || env == nil {
		return env, err
	}
	for _, envVar := range config.Env {
		if !awsCloud.IsEnvDeliveryManagedKey(envVar.Key) {
			env[envVar.Key] = envVar.Value
		}
	}
	return env, nil
}

func (d *identityDelivery) setup(config *schema.Identity, p *awsCloud.SetAuthContextParams) error {
	mode, err := deliveryMode(p.IdentityName, config)
	if err != nil {
		return err
	}
	p.Mode = mode
	session, _ := p.Credentials.(*types.AWSCredentials)
	if mode == awsCloud.DeliveryProfile {
		if err := awsCloud.SetupFiles(p.ProviderName, p.IdentityName, p.Credentials, p.BasePath, p.Realm); err != nil {
			return errors.Join(errUtils.ErrAwsAuth, err)
		}
	} else {
		options := awsCloud.DeliveryEnvironment{Mode: mode, Session: session, Profile: p.IdentityName}
		if err := options.ValidateSession(); err != nil {
			return err
		}
	}
	if err := awsCloud.SetAuthContext(p); err != nil {
		return errors.Join(errUtils.ErrAwsAuth, err)
	}
	if err := awsCloud.SetEnvironmentVariables(p.AuthContext, p.StackInfo, awsCloud.WithDelivery(mode, session)); err != nil {
		return errors.Join(errUtils.ErrAwsAuth, err)
	}
	if mode == awsCloud.DeliveryEnv {
		region := session.Region
		if p.AuthContext != nil && p.AuthContext.AWS != nil {
			region = p.AuthContext.AWS.Region
		}
		snapshot := *session
		d.mu.Lock()
		d.session, d.region = &snapshot, region
		d.mu.Unlock()
	}
	return nil
}

// cachedSession returns a copy so callers cannot mutate the session used for child processes.
func (d *identityDelivery) cachedSession(name string, config *schema.Identity) (*types.AWSCredentials, error) {
	mode, err := deliveryMode(name, config)
	if err != nil || mode == awsCloud.DeliveryProfile {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session == nil {
		return nil, errUtils.ErrNoCredentialsFound
	}
	snapshot := *d.session
	return &snapshot, nil
}

// credentialsExist reports the env-mode session for CredentialsExist. handled is false for profile
// delivery, whose callers keep checking the profile files.
func (d *identityDelivery) credentialsExist(name string, config *schema.Identity) (exists, handled bool, err error) {
	mode, err := deliveryMode(name, config)
	if err != nil {
		return false, true, err
	}
	if mode == awsCloud.DeliveryProfile {
		return false, false, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.session != nil, true, nil
}

// clear discards the env-mode session so a logged-out identity cannot hand it out again.
func (d *identityDelivery) clear() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.session, d.region = nil, ""
}

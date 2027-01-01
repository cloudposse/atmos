package aws

import (
	"fmt"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	atmosio "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/perf"
)

// CredentialDelivery selects the AWS credential source for a child process.
type CredentialDelivery string

const (
	DeliveryProfile CredentialDelivery = "profile"
	DeliveryEnv     CredentialDelivery = "env"
)

// ResolveCredentialDelivery defaults omitted settings to named profiles.
func ResolveCredentialDelivery(name string, credentials map[string]any) (CredentialDelivery, error) {
	// An empty value (`delivery:` or `delivery: null`) means unset, as in the rest of atmos.yaml.
	raw, exists := credentials["delivery"]
	if !exists || raw == nil {
		return DeliveryProfile, nil
	}
	value, _ := raw.(string)
	mode := CredentialDelivery(strings.TrimSpace(value))
	if mode == DeliveryProfile || mode == DeliveryEnv {
		return mode, nil
	}
	return "", errUtils.Build(errUtils.ErrInvalidCredentialDelivery).
		WithExplanationf("Invalid credentials.delivery for identity %q", name).
		WithHint("Set credentials.delivery to profile or env.").Err()
}

// DeliveryEnvironment carries the target identity's handoff options.
type DeliveryEnvironment struct {
	Mode            CredentialDelivery
	Profile         string
	CredentialsFile string
	ConfigFile      string
	Region          string
	Session         *types.AWSCredentials
}

// ValidateSession rejects missing keys before environment delivery.
func (d *DeliveryEnvironment) ValidateSession() error {
	if d.Session == nil || d.Session.AccessKeyID == "" || d.Session.SecretAccessKey == "" {
		return errUtils.Build(errUtils.ErrNoCredentialsFound).WithExplanationf("No session for identity %q", d.Profile).
			WithHint("Authenticate this identity in the current invocation (e.g. `atmos auth exec`, `atmos auth env --login`)").Err()
	}
	return nil
}

// PrepareDeliveryEnvironment isolates a child's credential source from inherited settings.
func PrepareDeliveryEnvironment(environ map[string]string, d *DeliveryEnvironment) (map[string]string, error) {
	defer perf.Track(nil, "aws.PrepareDeliveryEnvironment")()

	if d == nil {
		return nil, errUtils.ErrInvalidCredentialDelivery
	}
	switch d.Mode {
	case "", DeliveryProfile:
		return PrepareEnvironment(environ, d.Profile, d.CredentialsFile, d.ConfigFile, d.Region), nil
	case DeliveryEnv:
		if err := d.ValidateSession(); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%w for identity %q", errUtils.ErrInvalidCredentialDelivery, d.Profile)
	}
	region := d.Region
	if region == "" {
		region = d.Session.Region
	}
	result := PrepareEnvironment(environ, "", "", "", region)
	// Remove every case variant of the profile and session keys: on Windows an inherited
	// aws_profile selects the same variable as AWS_PROFILE.
	for key := range result {
		if IsEnvDeliveryManagedKey(key) {
			delete(result, key)
		}
	}
	ExportSession(result, d.Session)
	return result, nil
}

// envDeliveryProfileKeys select a shared profile and must not reach a child that receives a session.
var envDeliveryProfileKeys = []string{"AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_SDK_LOAD_CONFIG", "AWS_DEFAULT_PROFILE"}

// envDeliverySessionKeys carry the delivered session.
var envDeliverySessionKeys = []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN"}

// IsEnvDeliveryManagedKey reports whether env delivery owns a key: session keys always come from the
// session and profile keys stay unset. The comparison ignores case because Windows names are case-insensitive.
func IsEnvDeliveryManagedKey(key string) bool {
	for _, managed := range append(slices.Clone(envDeliveryProfileKeys), envDeliverySessionKeys...) {
		if strings.EqualFold(key, managed) {
			return true
		}
	}
	return false
}

// ExportSession registers AWS secrets for masking and exports the legacy token alias too.
func ExportSession(result map[string]string, session *types.AWSCredentials) {
	defer perf.Track(nil, "aws.ExportSession")()

	atmosio.RegisterSecretValue(session.AccessKeyID)
	atmosio.RegisterSecretValue(session.SecretAccessKey)
	atmosio.RegisterSecretValue(session.SessionToken)
	result["AWS_ACCESS_KEY_ID"] = session.AccessKeyID
	result["AWS_SECRET_ACCESS_KEY"] = session.SecretAccessKey
	result["AWS_SESSION_TOKEN"] = session.SessionToken
	result["AWS_SECURITY_TOKEN"] = session.SessionToken
}

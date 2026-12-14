package providers

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/cloud/aws/autherrors"
	"github.com/cloudposse/atmos/pkg/store"
)

// secretsManagerRoleSessionName identifies the STS sessions the Secrets Manager store opens.
const secretsManagerRoleSessionName = "atmos-asm-session"

// nonEmptyStringPtr returns value unchanged when it points to a non-empty string, else nil.
func nonEmptyStringPtr(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	return value
}

// readClient returns the client for read operations, assuming `read_role_arn` when set.
func (s *SecretsManagerStore) readClient(ctx context.Context) (SecretsManagerClient, error) {
	return s.clientForRole(ctx, s.readRoleArn)
}

// writeClient returns the client for write operations, assuming `write_role_arn` when set.
func (s *SecretsManagerStore) writeClient(ctx context.Context) (SecretsManagerClient, error) {
	return s.clientForRole(ctx, s.writeRoleArn)
}

// clientForRole returns the store's base client when roleArn is nil. Otherwise it assumes
// roleArn with the base credentials (default chain or Atmos Auth identity) and returns a
// client that uses the assumed role's temporary credentials, so least-privilege read and
// write roles are honored instead of silently using the base credentials.
func (s *SecretsManagerStore) clientForRole(ctx context.Context, roleArn *string) (SecretsManagerClient, error) {
	if roleArn == nil {
		return s.client, nil
	}

	baseConfig := aws.Config{Region: s.region}
	if s.awsConfig != nil {
		baseConfig = s.awsConfig.Copy()
	}

	// STS uses the same configuration as the store, including its endpoint, as the SSM store does:
	// local AWS emulators serve STS on the same endpoint as Secrets Manager.
	result, err := s.newSTSClient(baseConfig).AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         roleArn,
		RoleSessionName: aws.String(secretsManagerRoleSessionName),
	})
	if err != nil {
		return nil, assumeRoleError(*roleArn, err)
	}
	if result == nil || result.Credentials == nil {
		return nil, fmt.Errorf("%w %s: no credentials returned", store.ErrAssumeRole, *roleArn)
	}

	assumed := baseConfig.Copy()
	assumed.Credentials = credentials.NewStaticCredentialsProvider(
		aws.ToString(result.Credentials.AccessKeyId),
		aws.ToString(result.Credentials.SecretAccessKey),
		aws.ToString(result.Credentials.SessionToken),
	)
	return s.newClient(assumed), nil
}

// assumeRoleError wraps an AssumeRole failure. Expired or invalid credentials keep the
// authentication-unavailable marker; a refused role is a permission denial, so a value default
// cannot hide it.
func assumeRoleError(roleArn string, err error) error {
	cause := autherrors.Normalize(err)
	if !errors.Is(cause, errUtils.ErrAuthenticationUnavailable) && autherrors.IsAccessFailure(err) {
		return errors.Join(fmt.Errorf("%w %s", store.ErrAssumeRole, roleArn), store.ErrPermissionDenied, cause)
	}
	return errors.Join(fmt.Errorf("%w %s", store.ErrAssumeRole, roleArn), cause)
}

package providers

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"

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

	// The Secrets Manager endpoint override must not redirect STS requests: STS uses its own
	// endpoint (`sts_endpoint`) or the regional default.
	stsConfig := baseConfig.Copy()
	stsConfig.BaseEndpoint = nonEmptyStringPtr(&s.stsEndpoint)

	result, err := s.newSTSClient(stsConfig).AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         roleArn,
		RoleSessionName: aws.String(secretsManagerRoleSessionName),
	})
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w", store.ErrAssumeRole, *roleArn, autherrors.Normalize(err))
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

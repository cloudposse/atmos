package statestore

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/cloudposse/atmos/pkg/aws/identity"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

var (
	ErrAccount    = errors.New("AWS caller does not match the reviewed account")
	ErrProtection = errors.New("cannot confirm S3 owner, region, enabled versioning and required encryption")
)

type S3Options struct {
	Bucket, Region, Account, KMS string
	Auth                         *schema.AWSAuthContext
	Limit                        int64
	PathStyle                    bool
}

func S3(ctx context.Context, o *S3Options) (Store, error) {
	defer perf.Track(nil, "statestore.S3")()
	cfg, err := identity.LoadConfigWithAuth(ctx, o.Region, "", time.Hour, o.Auth)
	if err != nil {
		return Store{}, ErrStorage
	}
	client := s3.NewFromConfig(cfg, func(opts *s3.Options) { opts.UsePathStyle = o.PathStyle })
	store := s3Store(o, client)
	store.Identify = func(ctx context.Context) error {
		caller, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
		if err != nil || o.Account == "" || aws.ToString(caller.Account) != o.Account {
			return ErrAccount
		}
		return nil
	}
	store.Check = func(ctx context.Context) error { return o.preflight(ctx, client) }
	return store, nil
}

func (o *S3Options) preflight(ctx context.Context, c *s3.Client) error {
	location, err := c.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: &o.Bucket, ExpectedBucketOwner: &o.Account})
	if err != nil {
		return ErrProtection
	}
	region := string(location.LocationConstraint)
	if region == "" {
		region = "us-east-1"
	}
	if region != o.Region {
		return ErrProtection
	}
	v, err := c.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: &o.Bucket, ExpectedBucketOwner: &o.Account})
	if err != nil || v.Status != types.BucketVersioningStatusEnabled {
		return ErrProtection
	}
	enc, err := c.GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: &o.Bucket, ExpectedBucketOwner: &o.Account})
	if err != nil || enc.ServerSideEncryptionConfiguration == nil {
		return ErrProtection
	}
	return o.encryption(enc.ServerSideEncryptionConfiguration.Rules)
}

func (o *S3Options) encryption(rules []types.ServerSideEncryptionRule) error {
	if len(rules) != 1 || rules[0].ApplyServerSideEncryptionByDefault == nil {
		return ErrProtection
	}
	defaults := rules[0].ApplyServerSideEncryptionByDefault
	if o.KMS == "" && defaults.SSEAlgorithm == types.ServerSideEncryptionAes256 {
		return nil
	}
	if o.KMS != "" && defaults.SSEAlgorithm == types.ServerSideEncryptionAwsKms && aws.ToString(defaults.KMSMasterKeyID) == o.KMS {
		return nil
	}
	return ErrProtection
}

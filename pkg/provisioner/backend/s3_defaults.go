package backend

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
)

const (
	// Standard tags that Atmos sets on every bucket it provisions.
	tagKeyName        = "Name"
	tagKeyManagedBy   = "ManagedBy"
	tagValueManagedBy = "Atmos"

	// Maximum number of tags S3 accepts on one bucket.
	maxBucketTags = 50

	// S3 error codes returned when a bucket has no default encryption or no tags.
	s3ErrCodeNoEncryptionConfig = "ServerSideEncryptionConfigurationNotFoundError"
	s3ErrCodeNoTagSet           = "NoSuchTagSet"

	// S3 error code an S3-compatible service (for example Cloudflare R2) returns, with HTTP 501,
	// for an API it does not implement.
	s3ErrCodeNotImplemented = "NotImplemented"

	// Names of the bucket defaults, used in warnings about settings a service does not support.
	settingVersioning   = "versioning"
	settingPublicAccess = "public access block"
	settingEncryption   = "default encryption"
	settingTags         = "tags"
)

// applyBucketDefaults applies hardcoded defaults to an S3 bucket.
//
// On a new bucket (alreadyExisted=false) it sets:
// - Versioning: ENABLED
// - Encryption: AES-256 (SSE-S3)
// - Public Access: BLOCKED (all 4 settings)
// - Tags: Name=<bucket> and ManagedBy=Atmos
//
// On a bucket that already existed (alreadyExisted=true) it only strengthens the bucket and never
// weakens or removes existing settings:
//   - Versioning: ENABLED
//   - Encryption: an existing default encryption (for example SSE-KMS) is kept; AES-256 is applied
//     only when the bucket has no default encryption
//   - Public Access: BLOCKED (all 4 settings)
//   - Tags: existing tags are kept; Name and ManagedBy are added or updated
//
// If the bucket already existed, a warning is returned to inform the user which settings are
// applied. Warnings are returned instead of printed directly to avoid concurrent output issues
// when called inside a spinner.
//
// When allowUnsupported is true, a setting the service answers with NotImplemented (HTTP 501) is
// skipped with a warning instead of failing.
func applyBucketDefaults(ctx context.Context, client S3ClientAPI, bucket string, alreadyExisted, allowUnsupported bool) ([]string, error) {
	result := &defaultsResult{bucket: bucket, allowUnsupported: allowUnsupported}

	// Collect warning if modifying pre-existing bucket settings.
	if alreadyExisted {
		result.warnings = append(result.warnings, existingBucketWarning(bucket))
	}

	// 1. Enable versioning (ALWAYS).
	if err := enableVersioning(ctx, client, bucket); err != nil {
		result.record(settingVersioning, fmt.Errorf(errFormat, errUtils.ErrEnableVersioning, err))
	}
	// A setting the service does not support is skipped with a warning and never stops the later
	// steps. A real error stops them, as before.
	if len(result.errs) > 0 {
		return result.finish()
	}

	// Skip operations not supported by gofakes3 during testing.
	// These are tested separately with mocks in s3_test.go and s3_defaults_test.go.
	if getS3SkipUnsupportedTestOps() {
		return result.finish()
	}

	// 2. Block public access (ALWAYS) and 3. ensure default encryption, keeping any existing
	// configuration of an existing bucket. Neither step depends on the other, so both are
	// attempted even when one fails (for example, when the encryption of an existing bucket
	// cannot be read), and their errors are reported together.
	if err := blockPublicAccess(ctx, client, bucket); err != nil {
		result.record(settingPublicAccess, fmt.Errorf(errFormat, errUtils.ErrBlockPublicAccess, err))
	}
	result.record(settingEncryption, ensureDefaultEncryption(ctx, client, bucket, alreadyExisted))
	if len(result.errs) > 0 {
		return result.finish()
	}

	// 4. Apply standard tags, merged into the existing tags of an existing bucket.
	skipped, err := ensureStandardTags(ctx, client, bucket, alreadyExisted)
	result.record(settingTags, err)
	if len(skipped) > 0 {
		result.warnings = append(result.warnings, skippedTagsWarning(bucket, skipped))
	}

	return result.finish()
}

// defaultsResult collects the warnings and errors of the bucket defaults applied to one bucket.
type defaultsResult struct {
	bucket           string
	allowUnsupported bool
	warnings         []string
	skipped          []string
	errs             []error
}

// record notes the outcome of applying one setting. When unsupported settings are allowed, a
// setting the service does not implement is a warning, not an error, so S3-compatible services
// without the bucket-settings APIs (for example Cloudflare R2) can still be provisioned. Every
// other error is kept.
//
// A failed read of an existing bucket's default encryption is never skipped: without the read,
// Atmos cannot tell whether the bucket is protected, and it must not replace a rule it cannot see.
func (r *defaultsResult) record(setting string, err error) {
	switch {
	case err == nil:
	case r.allowUnsupported && isS3NotImplemented(err) && !errors.Is(err, errUtils.ErrReadBucketEncryption):
		log.Debug("S3 service does not support bucket setting", "bucket", r.bucket, "setting", setting, "error", err)
		r.warnings = append(r.warnings, unsupportedSettingWarning(r.bucket, setting))
		r.skipped = append(r.skipped, setting)
	default:
		r.errs = append(r.errs, err)
	}
}

// finish returns the warnings, or all errors joined when any setting failed. The error names the
// settings skipped as unsupported, so they are still reported when provisioning fails.
func (r *defaultsResult) finish() ([]string, error) {
	err := errors.Join(r.errs...)
	if err == nil {
		return r.warnings, nil
	}
	if len(r.skipped) > 0 {
		err = fmt.Errorf("%w\n(not applied, unsupported by the S3-compatible service: %s)", err, strings.Join(r.skipped, ", "))
	}
	return nil, err
}

// isS3NotImplemented reports whether err is the answer of a service that does not implement the
// called API: S3 error code NotImplemented with HTTP status 501. Both must match, so no other error
// is ever treated as an unsupported setting.
func isS3NotImplemented(err error) bool {
	if !hasS3ErrorCode(err, s3ErrCodeNotImplemented) {
		return false
	}
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotImplemented
}

// unsupportedSettingWarning reports a bucket default that was not applied because the service
// does not support it.
func unsupportedSettingWarning(bucket, setting string) string {
	return fmt.Sprintf("Bucket `%s`: %s not applied\n\n"+
		"The S3-compatible service does not support this setting (NotImplemented).", bucket, setting)
}

// existingBucketWarning describes the settings applied to a bucket that already existed.
func existingBucketWarning(bucket string) string {
	return fmt.Sprintf("Applying Atmos defaults to existing bucket `%s` where the service supports them\n\n"+
		"- Versioning will be ENABLED\n"+
		"- Public access will be BLOCKED (all 4 settings)\n"+
		"- Existing default encryption is kept; AES-256 is applied only if the bucket has none\n"+
		"- Tags Name and ManagedBy=Atmos will be added or updated; other tags are kept", bucket)
}

// skippedTagsWarning reports the standard tags that were not applied because the bucket has no
// room for them, so operators can free capacity and run the provisioning again.
func skippedTagsWarning(bucket string, skipped []string) string {
	return fmt.Sprintf("Standard tags not applied to bucket `%s`: %s\n\n"+
		"S3 allows at most %d tags per bucket and the existing custom tags were kept. "+
		"Remove unused tags and run the provisioning again to add them.",
		bucket, strings.Join(skipped, ", "), maxBucketTags)
}

// ensureDefaultEncryption applies AES-256 default encryption to a new bucket, or to an existing
// bucket that has no default encryption. An existing bucket's default encryption (for example
// SSE-KMS) is never replaced.
func ensureDefaultEncryption(ctx context.Context, client S3ClientAPI, bucket string, alreadyExisted bool) error {
	if alreadyExisted {
		configured, err := hasDefaultEncryption(ctx, client, bucket)
		if err != nil {
			return fmt.Errorf(errFormat, errUtils.ErrReadBucketEncryption, err)
		}
		if configured {
			return nil
		}
	}

	if err := enableEncryption(ctx, client, bucket); err != nil {
		return fmt.Errorf(errFormat, errUtils.ErrEnableEncryption, err)
	}
	return nil
}

// hasDefaultEncryption reports whether the bucket has a default encryption rule.
func hasDefaultEncryption(ctx context.Context, client S3ClientAPI, bucket string) (bool, error) {
	out, err := client.GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: aws.String(bucket)})
	if err != nil {
		if hasS3ErrorCode(err, s3ErrCodeNoEncryptionConfig) {
			return false, nil
		}
		return false, err
	}
	if out == nil || out.ServerSideEncryptionConfiguration == nil {
		return false, nil
	}
	for _, rule := range out.ServerSideEncryptionConfiguration.Rules {
		if rule.ApplyServerSideEncryptionByDefault != nil && rule.ApplyServerSideEncryptionByDefault.SSEAlgorithm != "" {
			return true, nil
		}
	}
	return false, nil
}

// ensureStandardTags sets the Name and ManagedBy tags. On an existing bucket the existing tags are
// read first and kept, so user tags are never removed. It returns the keys of the standard tags
// that were not applied because the bucket has no room for them.
//
// S3 replaces the whole tag set on write and offers no conditional write, so the tags are read
// immediately before the write, and the write happens only when a standard tag is missing or has
// a different value. A tag change another writer makes between the read and the write can still
// be overwritten.
func ensureStandardTags(ctx context.Context, client S3ClientAPI, bucket string, alreadyExisted bool) ([]string, error) {
	var existing []types.Tag
	if alreadyExisted {
		tags, err := bucketTags(ctx, client, bucket)
		if err != nil {
			return nil, fmt.Errorf(errFormat, errUtils.ErrReadBucketTags, err)
		}
		existing = tags
	}

	merged := mergeStandardTags(existing, bucket)
	skipped := missingStandardTags(merged)
	if len(skipped) > 0 {
		log.Warn("Bucket has no room for all standard tags; custom tags were kept", "bucket", bucket, "limit", maxBucketTags, "skipped", skipped)
	}
	if len(existing) > 0 && !tagsDiffer(existing, merged) {
		// Nothing to add or update.
		return skipped, nil
	}

	if err := applyTags(ctx, client, bucket, merged); err != nil {
		return nil, fmt.Errorf(errFormat, errUtils.ErrApplyTags, err)
	}
	return skipped, nil
}

// bucketTags returns the bucket's tags, or none when the bucket has no tag set.
func bucketTags(ctx context.Context, client S3ClientAPI, bucket string) ([]types.Tag, error) {
	out, err := client.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: aws.String(bucket)})
	if err != nil {
		if hasS3ErrorCode(err, s3ErrCodeNoTagSet) {
			return nil, nil
		}
		return nil, err
	}
	if out == nil {
		return nil, nil
	}
	return out.TagSet, nil
}

// missingStandardTags returns the standard tag keys the tags do not have.
func missingStandardTags(tags []types.Tag) []string {
	var missing []string
	for _, key := range []string{tagKeyName, tagKeyManagedBy} {
		found := false
		for _, tag := range tags {
			if aws.ToString(tag.Key) == key {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, key)
		}
	}
	return missing
}

// tagsDiffer reports whether two tag sets of the same length differ in any key or value.
func tagsDiffer(a, b []types.Tag) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if aws.ToString(a[i].Key) != aws.ToString(b[i].Key) || aws.ToString(a[i].Value) != aws.ToString(b[i].Value) {
			return true
		}
	}
	return false
}

// mergeStandardTags returns a new tag set holding the existing tags with Name and ManagedBy added
// or updated. Existing tags keep their order; missing standard tags are appended while the bucket
// stays within the S3 limit of 50 tags. Custom tags are never dropped to make room, so a standard
// tag that does not fit is skipped. The input slice is not modified.
func mergeStandardTags(existing []types.Tag, bucket string) []types.Tag {
	standard := []types.Tag{
		{Key: aws.String(tagKeyName), Value: aws.String(bucket)},
		{Key: aws.String(tagKeyManagedBy), Value: aws.String(tagValueManagedBy)},
	}

	merged := make([]types.Tag, 0, len(existing)+len(standard))
	merged = append(merged, existing...)
	for _, tag := range standard {
		replaced := false
		for i := range merged {
			if aws.ToString(merged[i].Key) == aws.ToString(tag.Key) {
				merged[i] = tag
				replaced = true
			}
		}
		if !replaced && len(merged) < maxBucketTags {
			merged = append(merged, tag)
		}
	}
	return merged
}

// hasS3ErrorCode reports whether err is an S3 API error with the given code.
func hasS3ErrorCode(err error, code string) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == code
}

// enableVersioning enables versioning on an S3 bucket.
func enableVersioning(ctx context.Context, client S3ClientAPI, bucket string) error {
	_, err := client.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
		Bucket: aws.String(bucket),
		VersioningConfiguration: &types.VersioningConfiguration{
			Status: types.BucketVersioningStatusEnabled,
		},
	})
	return err
}

// enableEncryption enables AES-256 encryption on an S3 bucket.
func enableEncryption(ctx context.Context, client S3ClientAPI, bucket string) error {
	_, err := client.PutBucketEncryption(ctx, &s3.PutBucketEncryptionInput{
		Bucket: aws.String(bucket),
		ServerSideEncryptionConfiguration: &types.ServerSideEncryptionConfiguration{
			Rules: []types.ServerSideEncryptionRule{
				{
					ApplyServerSideEncryptionByDefault: &types.ServerSideEncryptionByDefault{
						SSEAlgorithm: types.ServerSideEncryptionAes256,
					},
					// Note: BucketKeyEnabled only applies to SSE-KMS, not AES-256.
				},
			},
		},
	})
	return err
}

// blockPublicAccess blocks all public access to an S3 bucket.
func blockPublicAccess(ctx context.Context, client S3ClientAPI, bucket string) error {
	_, err := client.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{
		Bucket: aws.String(bucket),
		PublicAccessBlockConfiguration: &types.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			BlockPublicPolicy:     aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(true),
			RestrictPublicBuckets: aws.Bool(true),
		},
	})
	return err
}

// applyTags replaces the bucket's tag set with the given tags.
func applyTags(ctx context.Context, client S3ClientAPI, bucket string, tags []types.Tag) error {
	_, err := client.PutBucketTagging(ctx, &s3.PutBucketTaggingInput{
		Bucket:  aws.String(bucket),
		Tagging: &types.Tagging{TagSet: tags},
	})
	return err
}

package backend

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

const testKMSKeyARN = "arn:aws:kms:us-east-1:123456789012:key/11111111-2222-3333-4444-555555555555"

var errTestS3Read = errors.New("read failed")

// defaultsRecorder is a mock S3 client that records the writes made by applyS3BucketDefaults.
type defaultsRecorder struct {
	encryption    *types.ServerSideEncryptionConfiguration
	encryptionErr error
	tags          []types.Tag
	tagsErr       error
	publicErr     error
	// Errors returned by the writes, for services that reject them (for example NotImplemented).
	versioningErr    error
	putEncryptionErr error
	putTaggingErr    error

	getEncryptionCalls int
	getTaggingCalls    int
	putEncryption      *s3.PutBucketEncryptionInput
	putTagging         *s3.PutBucketTaggingInput
	putVersioning      bool
	putPublicAccess    bool
}

func (r *defaultsRecorder) client() *mockS3Client {
	return &mockS3Client{
		getBucketEncryptionFunc: func(_ context.Context, _ *s3.GetBucketEncryptionInput, _ ...func(*s3.Options)) (*s3.GetBucketEncryptionOutput, error) {
			r.getEncryptionCalls++
			if r.encryptionErr != nil {
				return nil, r.encryptionErr
			}
			return &s3.GetBucketEncryptionOutput{ServerSideEncryptionConfiguration: r.encryption}, nil
		},
		getBucketTaggingFunc: func(_ context.Context, _ *s3.GetBucketTaggingInput, _ ...func(*s3.Options)) (*s3.GetBucketTaggingOutput, error) {
			r.getTaggingCalls++
			if r.tagsErr != nil {
				return nil, r.tagsErr
			}
			return &s3.GetBucketTaggingOutput{TagSet: r.tags}, nil
		},
		putBucketEncryptionFunc: func(_ context.Context, params *s3.PutBucketEncryptionInput, _ ...func(*s3.Options)) (*s3.PutBucketEncryptionOutput, error) {
			r.putEncryption = params
			if r.putEncryptionErr != nil {
				return nil, r.putEncryptionErr
			}
			return &s3.PutBucketEncryptionOutput{}, nil
		},
		putBucketTaggingFunc: func(_ context.Context, params *s3.PutBucketTaggingInput, _ ...func(*s3.Options)) (*s3.PutBucketTaggingOutput, error) {
			r.putTagging = params
			if r.putTaggingErr != nil {
				return nil, r.putTaggingErr
			}
			return &s3.PutBucketTaggingOutput{}, nil
		},
		putBucketVersioningFunc: func(_ context.Context, _ *s3.PutBucketVersioningInput, _ ...func(*s3.Options)) (*s3.PutBucketVersioningOutput, error) {
			r.putVersioning = true
			if r.versioningErr != nil {
				return nil, r.versioningErr
			}
			return &s3.PutBucketVersioningOutput{}, nil
		},
		putPublicAccessBlockFunc: func(_ context.Context, _ *s3.PutPublicAccessBlockInput, _ ...func(*s3.Options)) (*s3.PutPublicAccessBlockOutput, error) {
			r.putPublicAccess = true
			if r.publicErr != nil {
				return nil, r.publicErr
			}
			return &s3.PutPublicAccessBlockOutput{}, nil
		},
	}
}

func kmsEncryption() *types.ServerSideEncryptionConfiguration {
	return &types.ServerSideEncryptionConfiguration{
		Rules: []types.ServerSideEncryptionRule{{
			ApplyServerSideEncryptionByDefault: &types.ServerSideEncryptionByDefault{
				SSEAlgorithm:   types.ServerSideEncryptionAwsKms,
				KMSMasterKeyID: aws.String(testKMSKeyARN),
			},
			BucketKeyEnabled: aws.Bool(true),
		}},
	}
}

func tag(key, value string) types.Tag {
	return types.Tag{Key: aws.String(key), Value: aws.String(value)}
}

// tagMap flattens a tag set for comparison.
func tagMap(tags []types.Tag) map[string]string {
	m := make(map[string]string, len(tags))
	for _, t := range tags {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m
}

func assertAES256Applied(t *testing.T, input *s3.PutBucketEncryptionInput) {
	t.Helper()
	require.NotNil(t, input, "AES-256 default encryption must be applied")
	require.Len(t, input.ServerSideEncryptionConfiguration.Rules, 1)
	assert.Equal(t, types.ServerSideEncryptionAes256,
		input.ServerSideEncryptionConfiguration.Rules[0].ApplyServerSideEncryptionByDefault.SSEAlgorithm)
}

func TestApplyS3BucketDefaults_ExistingKMSBucketKeepsKMS(t *testing.T) {
	r := &defaultsRecorder{encryption: kmsEncryption()}

	warnings, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
	require.NoError(t, err)

	assert.Equal(t, 1, r.getEncryptionCalls, "the existing encryption must be read")
	assert.Nil(t, r.putEncryption, "SSE-KMS must not be replaced with AES-256")
	assert.True(t, r.putVersioning, "versioning is still enabled")
	assert.True(t, r.putPublicAccess, "public access is still blocked")
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "Existing default encryption is kept")
	assert.NotContains(t, warnings[0], "will be replaced")
}

func TestApplyS3BucketDefaults_ExistingBucketEncryption(t *testing.T) {
	notFound := &smithy.GenericAPIError{Code: s3ErrCodeNoEncryptionConfig, Message: "no encryption"}
	tests := []struct {
		name       string
		recorder   *defaultsRecorder
		wantAES256 bool
	}{
		{name: "no encryption configuration gets AES-256", recorder: &defaultsRecorder{encryptionErr: notFound}, wantAES256: true},
		{name: "empty rule list gets AES-256", recorder: &defaultsRecorder{encryption: &types.ServerSideEncryptionConfiguration{}}, wantAES256: true},
		{name: "nil configuration gets AES-256", recorder: &defaultsRecorder{}, wantAES256: true},
		{
			name: "existing AES-256 is left alone",
			recorder: &defaultsRecorder{encryption: &types.ServerSideEncryptionConfiguration{Rules: []types.ServerSideEncryptionRule{{
				ApplyServerSideEncryptionByDefault: &types.ServerSideEncryptionByDefault{SSEAlgorithm: types.ServerSideEncryptionAes256},
			}}}},
			wantAES256: false,
		},
		{name: "existing SSE-KMS is left alone", recorder: &defaultsRecorder{encryption: kmsEncryption()}, wantAES256: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := applyS3BucketDefaults(context.Background(), tt.recorder.client(), "existing-bucket", true, false)
			require.NoError(t, err)
			if tt.wantAES256 {
				assertAES256Applied(t, tt.recorder.putEncryption)
			} else {
				assert.Nil(t, tt.recorder.putEncryption)
			}
		})
	}
}

func TestApplyS3BucketDefaults_ExistingBucketTagsMerged(t *testing.T) {
	existing := []types.Tag{tag("team", "platform"), tag("ManagedBy", "Terraform"), tag("cost-center", "42")}
	r := &defaultsRecorder{encryption: kmsEncryption(), tags: existing}

	_, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
	require.NoError(t, err)

	require.NotNil(t, r.putTagging)
	got := r.putTagging.Tagging.TagSet
	assert.Equal(t, map[string]string{
		"team":        "platform",
		"cost-center": "42",
		"ManagedBy":   "Atmos",
		"Name":        "existing-bucket",
	}, tagMap(got))
	// Existing tags keep their order; the missing Name tag is appended.
	require.Len(t, got, 4)
	assert.Equal(t, "team", aws.ToString(got[0].Key))
	assert.Equal(t, "Name", aws.ToString(got[3].Key))
	// The existing tags read from the bucket are not modified in place.
	assert.Equal(t, "Terraform", aws.ToString(existing[1].Value))
}

func TestApplyS3BucketDefaults_ExistingBucketWithoutTags(t *testing.T) {
	r := &defaultsRecorder{
		encryption: kmsEncryption(),
		tagsErr:    &smithy.GenericAPIError{Code: s3ErrCodeNoTagSet, Message: "no tags"},
	}

	_, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
	require.NoError(t, err)
	require.NotNil(t, r.putTagging)
	assert.Equal(t, map[string]string{"Name": "existing-bucket", "ManagedBy": "Atmos"}, tagMap(r.putTagging.Tagging.TagSet))
}

// A new bucket keeps the original behavior: nothing is read, AES-256 is set and the tag set is
// exactly Name and ManagedBy.
func TestApplyS3BucketDefaults_NewBucketDoesNotReadExistingSettings(t *testing.T) {
	r := &defaultsRecorder{encryption: kmsEncryption(), tags: []types.Tag{tag("team", "platform")}}

	warnings, err := applyS3BucketDefaults(context.Background(), r.client(), "new-bucket", false, false)
	require.NoError(t, err)

	assert.Empty(t, warnings)
	assert.Zero(t, r.getEncryptionCalls, "a new bucket's encryption is not read")
	assert.Zero(t, r.getTaggingCalls, "a new bucket's tags are not read")
	assertAES256Applied(t, r.putEncryption)
	require.NotNil(t, r.putTagging)
	got := r.putTagging.Tagging.TagSet
	require.Len(t, got, 2)
	assert.Equal(t, "Name", aws.ToString(got[0].Key))
	assert.Equal(t, "new-bucket", aws.ToString(got[0].Value))
	assert.Equal(t, "ManagedBy", aws.ToString(got[1].Key))
	assert.Equal(t, "Atmos", aws.ToString(got[1].Value))
}

// Read failures stop provisioning instead of overwriting settings that could not be checked.
func TestApplyS3BucketDefaults_ExistingBucketReadFailures(t *testing.T) {
	tests := []struct {
		name     string
		recorder *defaultsRecorder
		wantErr  error
	}{
		{
			name:     "encryption read fails",
			recorder: &defaultsRecorder{encryptionErr: errTestS3Read},
			wantErr:  errUtils.ErrReadBucketEncryption,
		},
		{
			name:     "encryption read denied",
			recorder: &defaultsRecorder{encryptionErr: &smithy.GenericAPIError{Code: "AccessDenied"}},
			wantErr:  errUtils.ErrReadBucketEncryption,
		},
		{
			name:     "tags read fails",
			recorder: &defaultsRecorder{encryption: kmsEncryption(), tagsErr: errTestS3Read},
			wantErr:  errUtils.ErrReadBucketTags,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			warnings, err := applyS3BucketDefaults(context.Background(), tt.recorder.client(), "existing-bucket", true, false)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, warnings)
			assert.Nil(t, tt.recorder.putEncryption, "encryption must not be written after a failed read")
			assert.Nil(t, tt.recorder.putTagging, "tags must not be written after a failed read")
			assert.True(t, tt.recorder.putVersioning, "versioning is enabled before any read")
			assert.True(t, tt.recorder.putPublicAccess, "public access is blocked before any read can fail")
		})
	}
}

func TestMergeStandardTags(t *testing.T) {
	tests := []struct {
		name     string
		existing []types.Tag
		want     []types.Tag
	}{
		{
			name: "no existing tags",
			want: []types.Tag{tag("Name", "b"), tag("ManagedBy", "Atmos")},
		},
		{
			name:     "standard tags are refreshed in place",
			existing: []types.Tag{tag("Name", "old"), tag("env", "prod"), tag("ManagedBy", "Terraform")},
			want:     []types.Tag{tag("Name", "b"), tag("env", "prod"), tag("ManagedBy", "Atmos")},
		},
		{
			name:     "tag keys are case-sensitive",
			existing: []types.Tag{tag("name", "keep")},
			want:     []types.Tag{tag("name", "keep"), tag("Name", "b"), tag("ManagedBy", "Atmos")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeStandardTags(tt.existing, "b")
			require.Len(t, got, len(tt.want))
			for i := range tt.want {
				assert.Equal(t, aws.ToString(tt.want[i].Key), aws.ToString(got[i].Key), "key %d", i)
				assert.Equal(t, aws.ToString(tt.want[i].Value), aws.ToString(got[i].Value), "value %d", i)
			}
		})
	}
}

// customTags builds n custom tags that use neither standard key.
func customTags(n int) []types.Tag {
	tags := make([]types.Tag, n)
	for i := range tags {
		tags[i] = tag(fmt.Sprintf("custom-%d", i), "v")
	}
	return tags
}

// S3 accepts at most 50 tags: custom tags are always kept and standard tags that do not fit are skipped.
func TestMergeStandardTags_TagLimit(t *testing.T) {
	tests := []struct {
		name     string
		existing []types.Tag
		wantLen  int
		wantKeys []string
	}{
		{name: "48 custom tags leave room for both", existing: customTags(48), wantLen: 50, wantKeys: []string{"Name", "ManagedBy"}},
		{name: "49 custom tags leave room for Name only", existing: customTags(49), wantLen: 50, wantKeys: []string{"Name"}},
		{name: "50 custom tags leave no room", existing: customTags(50), wantLen: 50},
		{
			name:     "50 tags with both standard keys are refreshed in place",
			existing: append(customTags(48), tag("Name", "old"), tag("ManagedBy", "Terraform")),
			wantLen:  50,
			wantKeys: []string{"Name", "ManagedBy"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeStandardTags(tt.existing, "b")
			require.Len(t, got, tt.wantLen)
			for i, existing := range tt.existing {
				if aws.ToString(existing.Key) == "Name" || aws.ToString(existing.Key) == "ManagedBy" {
					continue
				}
				assert.Equal(t, aws.ToString(existing.Key), aws.ToString(got[i].Key), "custom tag %d kept", i)
			}
			keys := map[string]string{}
			for _, g := range got {
				keys[aws.ToString(g.Key)] = aws.ToString(g.Value)
			}
			for _, want := range tt.wantKeys {
				assert.Contains(t, keys, want)
			}
			if len(tt.wantKeys) == 0 {
				assert.NotContains(t, keys, "Name")
				assert.NotContains(t, keys, "ManagedBy")
			}
		})
	}
}

// With no room for any standard tag, the existing tags are left untouched and nothing is written.
func TestEnsureStandardTags_FullTagSetIsNotRewritten(t *testing.T) {
	r := &defaultsRecorder{encryption: kmsEncryption(), tags: customTags(50)}
	_, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
	require.NoError(t, err)
	assert.Nil(t, r.putTagging)
}

// The merged tag set does not share its backing array with the input.
func TestMergeStandardTags_DoesNotAliasInput(t *testing.T) {
	existing := []types.Tag{tag("env", "prod")}

	got := mergeStandardTags(existing, "b")
	got[0] = tag("env", "changed")
	assert.Equal(t, "prod", aws.ToString(existing[0].Value), "result to input isolation")

	existing[0] = tag("env", "mutated")
	assert.Equal(t, "changed", aws.ToString(got[0].Value), "input to result isolation")
}

// With the gofakes3 skip enabled, only versioning is written and nothing is read.
func TestApplyS3BucketDefaults_SkipUnsupportedTestOps(t *testing.T) {
	SetS3SkipUnsupportedTestOps(true)
	t.Cleanup(func() { SetS3SkipUnsupportedTestOps(false) })

	r := &defaultsRecorder{encryption: kmsEncryption()}
	warnings, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	assert.True(t, r.putVersioning)
	assert.Zero(t, r.getEncryptionCalls)
	assert.Zero(t, r.getTaggingCalls)
	assert.Nil(t, r.putEncryption)
	assert.Nil(t, r.putTagging)
}

// When custom tags leave no room for a standard tag, the result says which standard tags were not
// applied, so the operator can free capacity and retry.
func TestApplyS3BucketDefaults_ReportsSkippedStandardTags(t *testing.T) {
	tests := []struct {
		name        string
		existing    []types.Tag
		wantSkipped string
	}{
		{name: "no room for either standard tag", existing: customTags(50), wantSkipped: "Name, ManagedBy"},
		{name: "room for Name only", existing: customTags(49), wantSkipped: "ManagedBy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &defaultsRecorder{encryption: kmsEncryption(), tags: tt.existing}
			warnings, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
			require.NoError(t, err)
			require.Len(t, warnings, 2, "the existing-bucket warning and the skipped-tags warning")
			assert.Contains(t, warnings[1], "Standard tags not applied to bucket `existing-bucket`: "+tt.wantSkipped)
			assert.Contains(t, warnings[1], "50 tags")
		})
	}
}

// With room for both standard tags, no skipped-tags warning is returned.
func TestApplyS3BucketDefaults_NoSkippedTagsWarningWhenTagsFit(t *testing.T) {
	r := &defaultsRecorder{encryption: kmsEncryption(), tags: customTags(48)}
	warnings, err := applyS3BucketDefaults(context.Background(), r.client(), "existing-bucket", true, false)
	require.NoError(t, err)
	require.Len(t, warnings, 1)
	assert.NotContains(t, warnings[0], "not applied")
}

// TestApplyS3BucketDefaults_PublicAccessFailureStillAppliesEncryption verifies that the public
// access block and the default encryption do not depend on each other: a failed public access
// write still lets encryption be applied, and both failures are reported together.
func TestApplyS3BucketDefaults_PublicAccessFailureStillAppliesEncryption(t *testing.T) {
	tests := []struct {
		name           string
		recorder       *defaultsRecorder
		alreadyExisted bool
		wantErrs       []error
	}{
		{
			name:     "new bucket",
			recorder: &defaultsRecorder{publicErr: errTestS3Read},
			wantErrs: []error{errUtils.ErrBlockPublicAccess},
		},
		{
			name:           "existing bucket without encryption",
			recorder:       &defaultsRecorder{publicErr: errTestS3Read, encryptionErr: &smithy.GenericAPIError{Code: s3ErrCodeNoEncryptionConfig}},
			alreadyExisted: true,
			wantErrs:       []error{errUtils.ErrBlockPublicAccess},
		},
		{
			name:           "both steps fail",
			recorder:       &defaultsRecorder{publicErr: errTestS3Read, encryptionErr: errTestS3Read},
			alreadyExisted: true,
			wantErrs:       []error{errUtils.ErrBlockPublicAccess, errUtils.ErrReadBucketEncryption},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			warnings, err := applyS3BucketDefaults(context.Background(), tt.recorder.client(), "bucket", tt.alreadyExisted, false)
			for _, want := range tt.wantErrs {
				require.ErrorIs(t, err, want)
			}
			assert.Nil(t, warnings)
			assert.True(t, tt.recorder.putPublicAccess, "the public access block is attempted")
			if len(tt.wantErrs) == 1 {
				assertAES256Applied(t, tt.recorder.putEncryption)
			}
			assert.Nil(t, tt.recorder.putTagging, "tags are not written after a failed step")
		})
	}
}

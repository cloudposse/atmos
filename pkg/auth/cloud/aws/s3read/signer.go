// Package s3read signs direct S3 reads using only explicitly supplied credentials.
package s3read

import (
	"context"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/cloudposse/atmos/pkg/perf"
)

type Signer struct {
	credentials aws.Credentials
	region      string
}

// New rejects incomplete credentials without consulting the AWS default chain.
func New(region, accessKey, secret, token string) *Signer {
	defer perf.Track(nil, "s3read.New")()
	credentials := aws.Credentials{AccessKeyID: accessKey, SecretAccessKey: secret, SessionToken: token}
	if !credentials.HasKeys() || region == "" {
		return nil
	}
	return &Signer{region: region, credentials: credentials}
}

// Sign adds the S3 signature to a validated bodyless request.
func (s *Signer) Sign(ctx context.Context, r *http.Request) error {
	defer perf.Track(nil, "s3read.Signer.Sign")()
	// S3 includes the digest of the empty payload and uses the escaped path as-is.
	const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	r.Header.Set("X-Amz-Content-Sha256", emptySHA256)
	return v4.NewSigner().SignHTTP(ctx, s.credentials, r, emptySHA256, "s3", s.region, time.Now(), func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
}

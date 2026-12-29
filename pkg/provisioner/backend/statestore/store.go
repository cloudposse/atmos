// Package statestore provides create-only cloud objects for state adoption.
package statestore

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/cloudposse/atmos/pkg/perf"
)

var ErrStorage = errors.New("destination unavailable or conditional creation failed")

type Store struct {
	Identify, Check func(context.Context) error
	Read            func(context.Context, string) ([]byte, error)
	Create          func(context.Context, string, []byte) error
	Provision       func(context.Context) error
}

func Azure(account, container string, limit int64) (Store, error) {
	defer perf.Track(nil, "statestore.Azure")()
	credential, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		return Store{}, ErrStorage
	}
	return azureStore("https://"+account+".blob.core.windows.net/"+container+"/", credential, limit), nil
}

func bounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(b) == 0 || int64(len(b)) > limit {
		return nil, ErrStorage
	}
	return b, nil
}

func s3Store(o *S3Options, client *s3.Client) Store {
	return Store{
		Read: func(ctx context.Context, key string) ([]byte, error) {
			out, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: &o.Bucket, ExpectedBucketOwner: &o.Account, Key: &key})
			var absent *types.NoSuchKey
			if errors.As(err, &absent) {
				return nil, nil
			}
			if err != nil {
				return nil, ErrStorage
			}
			defer out.Body.Close()
			return bounded(out.Body, o.Limit)
		},
		Create: func(ctx context.Context, key string, b []byte) error {
			in := &s3.PutObjectInput{Bucket: &o.Bucket, ExpectedBucketOwner: &o.Account, Key: &key, Body: bytes.NewReader(b), IfNoneMatch: aws.String("*"), ServerSideEncryption: types.ServerSideEncryptionAes256}
			if o.KMS != "" {
				in.ServerSideEncryption = types.ServerSideEncryptionAwsKms
				in.SSEKMSKeyId = &o.KMS
			}
			_, err := client.PutObject(ctx, in)
			if err != nil {
				return ErrStorage
			}
			return nil
		},
	}
}

func azureStore(prefix string, credential azcore.TokenCredential, limit int64) Store {
	return Store{
		Read: func(ctx context.Context, key string) ([]byte, error) {
			client, err := blockblob.NewClient(prefix+key, credential, nil)
			if err != nil {
				return nil, ErrStorage
			}
			response, err := client.DownloadStream(ctx, nil)
			var missing *azcore.ResponseError
			if errors.As(err, &missing) && missing.ErrorCode == "BlobNotFound" {
				return nil, nil
			}
			if err != nil {
				return nil, ErrStorage
			}
			defer response.Body.Close()
			return bounded(response.Body, limit)
		},
		Create: func(ctx context.Context, key string, b []byte) error {
			client, err := blockblob.NewClient(prefix+key, credential, nil)
			if err != nil {
				return ErrStorage
			}
			star := azcore.ETag("*")
			_, err = client.Upload(ctx, streaming.NopCloser(bytes.NewReader(b)), &blockblob.UploadOptions{AccessConditions: &blob.AccessConditions{ModifiedAccessConditions: &blob.ModifiedAccessConditions{IfNoneMatch: &star}}})
			if err != nil {
				return ErrStorage
			}
			return nil
		},
	}
}

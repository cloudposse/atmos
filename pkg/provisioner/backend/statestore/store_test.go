package statestore

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Route both AWS clients to the same synthetic account. No ambient profile,
// instance credentials or externally configured endpoint should be used.
func fixtureOptions(t *testing.T, handler http.HandlerFunc) *S3Options {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	for _, key := range []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "AWS_ENDPOINT_URL_STS"} {
		t.Setenv(key, server.URL)
	}
	for _, key := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_SESSION_TOKEN", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN"} {
		t.Setenv(key, "")
	}
	t.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "false")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", "fixture")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "fixture")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
	return &S3Options{Bucket: "fixture", Region: "us-east-1", Account: "123456789012", Limit: 5, PathStyle: true}
}

func TestStateObjectConditions(t *testing.T) {
	ctx := t.Context()
	opts := fixtureOptions(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "123456789012", r.Header.Get("X-Amz-Expected-Bucket-Owner"))
		switch r.Method {
		case http.MethodPut:
			assert.Equal(t, "*", r.Header.Get("If-None-Match"))
			b, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, "state", string(b))
			if r.URL.Path == "/fixture/kms" {
				assert.Equal(t, "aws:kms", r.Header.Get("X-Amz-Server-Side-Encryption"))
				assert.Equal(t, "key-id", r.Header.Get("X-Amz-Server-Side-Encryption-Aws-Kms-Key-Id"))
				return
			}
			assert.Equal(t, "AES256", r.Header.Get("X-Amz-Server-Side-Encryption"))
			if r.URL.Path == "/fixture/occupied" {
				w.WriteHeader(http.StatusPreconditionFailed)
			}
		case http.MethodGet:
			switch r.URL.Path {
			case "/fixture/missing":
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, "<Error><Code>NoSuchKey</Code></Error>")
			case "/fixture/denied":
				w.WriteHeader(http.StatusForbidden)
			case "/fixture/large":
				fmt.Fprint(w, "state!")
			case "/fixture/exact":
				fmt.Fprint(w, "state")
			case "/fixture/empty":
			default:
				t.Errorf("unexpected object %s", r.URL.Path)
			}
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	})
	store, err := S3(ctx, opts)
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, "new", []byte("state")))
	require.ErrorIs(t, store.Create(ctx, "occupied", []byte("state")), ErrStorage)
	opts.KMS = "key-id"
	require.NoError(t, store.Create(ctx, "kms", []byte("state")))
	b, err := store.Read(ctx, "missing")
	require.NoError(t, err)
	require.Nil(t, b)
	b, err = store.Read(ctx, "exact")
	require.NoError(t, err)
	require.Equal(t, "state", string(b))
	for _, key := range []string{"empty", "large", "denied"} {
		b, err = store.Read(ctx, key)
		require.ErrorIs(t, err, ErrStorage, key)
		require.Nil(t, b)
	}
}

func TestStatePreflight(t *testing.T) {
	for _, failure := range []string{"", "location", "region", "versioning", "encryption", "disabled", "empty", "kms", "wrong-key", "account"} {
		t.Run("bucket-"+failure, func(t *testing.T) {
			opts := fixtureOptions(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				if r.Method == http.MethodPost {
					fmt.Fprint(w, "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>")
					return
				}
				query := r.URL.Query()
				if failure != "" && query.Has(failure) {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				switch {
				case query.Has("location"):
					region := ""
					if failure == "region" {
						region = "eu-west-1"
					}
					fmt.Fprintf(w, "<LocationConstraint>%s</LocationConstraint>", region)
				case query.Has("versioning"):
					status := "Enabled"
					if failure == "disabled" {
						status = "Suspended"
					}
					fmt.Fprintf(w, "<VersioningConfiguration><Status>%s</Status></VersioningConfiguration>", status)
				case query.Has("encryption"):
					if failure == "empty" {
						fmt.Fprint(w, "<ServerSideEncryptionConfiguration/>")
						return
					}
					algorithm := "AES256"
					if failure == "kms" || failure == "wrong-key" {
						algorithm = "aws:kms"
					}
					fmt.Fprintf(w, "<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>%s</SSEAlgorithm><KMSMasterKeyID>key</KMSMasterKeyID></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>", algorithm)
				default:
					t.Errorf("unexpected preflight %s", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			if failure == "kms" {
				opts.KMS = "key"
			}
			if failure == "wrong-key" {
				opts.KMS = "other"
			}
			if failure == "account" {
				opts.Account = "000000000000"
			}
			ctx := t.Context()
			store, err := S3(ctx, opts)
			require.NoError(t, err)
			if failure == "account" {
				require.ErrorIs(t, store.Identify(ctx), ErrAccount)
				return
			}
			require.NoError(t, store.Identify(ctx))
			err = store.Check(ctx)
			if failure == "" || failure == "kms" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrProtection)
			}
		})
	}
}

type deniedToken struct{}

func (deniedToken) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{}, ErrAccount
}

func TestBlobRefusesUnavailableCredentials(t *testing.T) {
	for _, endpoint := range []string{"https://127.0.0.1:1/container/", "https://%/"} {
		store := azureStore(endpoint, deniedToken{}, 12)
		b, err := store.Read(t.Context(), "key")
		require.Nil(t, b)
		require.ErrorIs(t, err, ErrStorage)
		require.ErrorIs(t, store.Create(t.Context(), "key", []byte("fixture")), ErrStorage)
	}
	_, err := bounded(strings.NewReader("overflow"), 3)
	require.ErrorIs(t, err, ErrStorage)
}

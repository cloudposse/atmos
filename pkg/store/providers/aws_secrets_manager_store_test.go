package providers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/store"
)

// fakeSecretsManager is an in-memory SecretsManagerClient for testing the ASM store logic.
type fakeSecretsManager struct {
	data map[string]string

	createErr   error // returned by CreateSecret when set.
	putErr      error // returned by PutSecretValue (overrides the not-found-on-missing default).
	getErr      error // returned by GetSecretValue when set.
	describeErr error // returned by DescribeSecret when set.
	delErr      error // returned by DeleteSecret when set.
	listErr     error // returned by ListSecrets when set.

	// nilOutputOnGet makes GetSecretValue return a nil output without an error.
	nilOutputOnGet bool
	// nilStringOnGet makes GetSecretValue return an output with a nil SecretString.
	nilStringOnGet bool

	// getCalls counts GetSecretValue invocations so tests can assert Has does not decrypt.
	getCalls int
}

func newFakeSecretsManager() *fakeSecretsManager {
	return &fakeSecretsManager{data: make(map[string]string)}
}

func (f *fakeSecretsManager) CreateSecret(_ context.Context, in *secretsmanager.CreateSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.data[aws.ToString(in.Name)] = aws.ToString(in.SecretString)
	return &secretsmanager.CreateSecretOutput{}, nil
}

func (f *fakeSecretsManager) PutSecretValue(_ context.Context, in *secretsmanager.PutSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error) {
	if f.putErr != nil {
		return nil, f.putErr
	}
	id := aws.ToString(in.SecretId)
	if _, ok := f.data[id]; !ok {
		return nil, &smtypes.ResourceNotFoundException{}
	}
	f.data[id] = aws.ToString(in.SecretString)
	return &secretsmanager.PutSecretValueOutput{}, nil
}

func (f *fakeSecretsManager) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.nilOutputOnGet {
		return nil, nil
	}
	id := aws.ToString(in.SecretId)
	v, ok := f.data[id]
	if !ok {
		return nil, &smtypes.ResourceNotFoundException{}
	}
	if f.nilStringOnGet {
		return &secretsmanager.GetSecretValueOutput{}, nil
	}
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String(v)}, nil
}

// DescribeSecret returns metadata only (no SecretString), so it never decrypts the value.
func (f *fakeSecretsManager) DescribeSecret(_ context.Context, in *secretsmanager.DescribeSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.DescribeSecretOutput, error) {
	if f.describeErr != nil {
		return nil, f.describeErr
	}
	id := aws.ToString(in.SecretId)
	if _, ok := f.data[id]; !ok {
		return nil, &smtypes.ResourceNotFoundException{}
	}
	return &secretsmanager.DescribeSecretOutput{Name: aws.String(id)}, nil
}

func (f *fakeSecretsManager) DeleteSecret(_ context.Context, in *secretsmanager.DeleteSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.DeleteSecretOutput, error) {
	if f.delErr != nil {
		return nil, f.delErr
	}
	delete(f.data, aws.ToString(in.SecretId))
	return &secretsmanager.DeleteSecretOutput{}, nil
}

// ListSecrets emulates the real API's server-side, case-sensitive "name" prefix filter.
func (f *fakeSecretsManager) ListSecrets(_ context.Context, in *secretsmanager.ListSecretsInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretsOutput, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var prefix string
	if len(in.Filters) > 0 && len(in.Filters[0].Values) > 0 {
		prefix = in.Filters[0].Values[0]
	}
	var entries []smtypes.SecretListEntry
	for name := range f.data {
		if prefix == "" || strings.HasPrefix(name, prefix) {
			entries = append(entries, smtypes.SecretListEntry{Name: aws.String(name)})
		}
	}
	return &secretsmanager.ListSecretsOutput{SecretList: entries}, nil
}

func newTestASMStore(client SecretsManagerClient) *SecretsManagerStore {
	delim := "-"
	return &SecretsManagerStore{
		client:         client,
		prefix:         "atmos/secrets",
		stackDelimiter: &delim,
		region:         "us-east-1",
	}
}

func TestSecretsManagerStore_SetCreatesThenUpdates(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake)

	// First Set creates (PutSecretValue returns ResourceNotFound, then CreateSecret).
	require.NoError(t, s.Set("prod", "api", "API_KEY", "v1"))
	got, err := s.Get("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.Equal(t, "v1", got)

	// Second Set updates via PutSecretValue.
	require.NoError(t, s.Set("prod", "api", "API_KEY", "v2"))
	got, err = s.Get("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.Equal(t, "v2", got)
}

func TestSecretsManagerStore_SetPreservesStructuredJSONString(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake)

	require.NoError(t, s.Set("prod", "api", "DB_CONFIG", `{"username":"demo","password":"secret"}`))

	got, err := s.Get("prod", "api", "DB_CONFIG")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"username": "demo", "password": "secret"}, got)
}

func TestSecretsManagerStore_DeleteAndHas(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake)

	require.NoError(t, s.Set("prod", "api", "API_KEY", "v1"))

	// Has uses DescribeSecret (present -> true) without retrieving/decrypting the value.
	fake.getCalls = 0
	has, err := s.Has("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.True(t, has)
	assert.Zero(t, fake.getCalls, "Has must not call GetSecretValue (no decrypt) for an existing secret")

	require.NoError(t, s.Delete("prod", "api", "API_KEY"))

	// After delete, DescribeSecret returns ResourceNotFound -> Has reports false, still no decrypt.
	fake.getCalls = 0
	has, err = s.Has("prod", "api", "API_KEY")
	require.NoError(t, err)
	assert.False(t, has)
	assert.Zero(t, fake.getCalls, "Has must not call GetSecretValue (no decrypt) for a missing secret")
}

func TestSecretsManagerStore_ImplementsInterfaces(t *testing.T) {
	var s store.Store = newTestASMStore(newFakeSecretsManager())
	_, ok := s.(store.DeletableStore)
	assert.True(t, ok)
	_, ok = s.(store.StatusStore)
	assert.True(t, ok)
}

func TestNewSecretsManagerStore_RegionRequired(t *testing.T) {
	_, err := NewSecretsManagerStore(SecretsManagerStoreOptions{}, "")
	assert.ErrorIs(t, err, store.ErrRegionRequired)
}

func TestNewSecretsManagerStore_DefersClientForIdentity(t *testing.T) {
	// With an identity name set, client init is deferred (lazy) and must not require AWS config.
	prefix := "atmos"
	delim := "_"
	s, err := NewSecretsManagerStore(SecretsManagerStoreOptions{
		Region:         "us-west-2",
		Prefix:         &prefix,
		StackDelimiter: &delim,
	}, "aws/admin")
	require.NoError(t, err)
	asm, ok := s.(*SecretsManagerStore)
	require.True(t, ok)
	assert.Equal(t, "us-west-2", asm.region)
	assert.Equal(t, "atmos", asm.prefix)
	require.NotNil(t, asm.stackDelimiter)
	assert.Equal(t, "_", *asm.stackDelimiter)
	assert.Equal(t, "aws/admin", asm.identityName)
	assert.Nil(t, asm.client, "identity-based store must defer client creation")
}

func TestNewSecretsManagerStore_DefersClientWithoutIdentity(t *testing.T) {
	s, err := NewSecretsManagerStore(SecretsManagerStoreOptions{
		Region: "us-west-2",
	}, "")
	require.NoError(t, err)

	asm, ok := s.(*SecretsManagerStore)
	require.True(t, ok)
	assert.Equal(t, "us-west-2", asm.region)
	assert.Empty(t, asm.identityName)
	assert.Nil(t, asm.client, "default-credential store must defer client creation")
}

func TestNewSecretsManagerStore_DefaultStackDelimiter(t *testing.T) {
	// No explicit delimiter and an identity (to avoid touching real AWS) yields the "-" default.
	s, err := NewSecretsManagerStore(SecretsManagerStoreOptions{Region: "us-east-1"}, "aws/admin")
	require.NoError(t, err)
	asm := s.(*SecretsManagerStore)
	require.NotNil(t, asm.stackDelimiter)
	assert.Equal(t, "-", *asm.stackDelimiter)
}

func TestSecretsManagerStore_KeyBuilding(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake) // prefix "atmos/secrets", delimiter "-".

	require.NoError(t, s.Set("plat-prod-ue1", "vpc/flow-logs", "API_KEY", "v"))
	// stack split on "-", component split on "/", joined with "/" final delimiter.
	const wantID = "atmos/secrets/plat/prod/ue1/vpc/flow-logs/API_KEY"
	_, ok := fake.data[wantID]
	assert.True(t, ok, "expected secret id %q, have %v", wantID, fake.data)
}

func TestSecretsManagerStore_Set_Validation(t *testing.T) {
	s := newTestASMStore(newFakeSecretsManager())
	assert.ErrorIs(t, s.Set("prod", "api", "", "v"), store.ErrEmptyKey)
	assert.ErrorIs(t, s.Set("prod", "api", "k", nil), store.ErrNilValue)
}

// TestSecretsManagerStore_ScopedCoordinates proves the empty-segment contract for scoped secret
// coordinates: a stack-scoped coordinate (empty component) omits the component segment, and a
// global coordinate (empty stack and component) collapses to `prefix/key`.
func TestSecretsManagerStore_ScopedCoordinates(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake) // prefix "atmos/secrets", delimiter "-".

	require.NoError(t, s.Set("plat-prod-ue1", "", "STACK_KEY", "stack-v"))
	_, ok := fake.data["atmos/secrets/plat/prod/ue1/STACK_KEY"]
	assert.True(t, ok, "expected stack-scoped secret id, have %v", fake.data)

	require.NoError(t, s.Set("", "", "GLOBAL_KEY", "global-v"))
	_, ok = fake.data["atmos/secrets/GLOBAL_KEY"]
	assert.True(t, ok, "expected global secret id, have %v", fake.data)

	got, err := s.Get("plat-prod-ue1", "", "STACK_KEY")
	require.NoError(t, err)
	assert.Equal(t, "stack-v", got)

	got, err = s.Get("", "", "GLOBAL_KEY")
	require.NoError(t, err)
	assert.Equal(t, "global-v", got)

	require.NoError(t, s.Delete("", "", "GLOBAL_KEY"))
	_, ok = fake.data["atmos/secrets/GLOBAL_KEY"]
	assert.False(t, ok, "expected global secret id deleted, have %v", fake.data)
}

func TestSecretsManagerStore_Get_Validation(t *testing.T) {
	s := newTestASMStore(newFakeSecretsManager())
	_, err := s.Get("prod", "api", "")
	assert.ErrorIs(t, err, store.ErrEmptyKey)
}

func TestSecretsManagerStore_Delete_Validation(t *testing.T) {
	s := newTestASMStore(newFakeSecretsManager())
	assert.ErrorIs(t, s.Delete("prod", "api", ""), store.ErrEmptyKey)
}

func TestSecretsManagerStore_GetKey(t *testing.T) {
	t.Run("prefix is not added to key", func(t *testing.T) {
		fake := newFakeSecretsManager()
		fake.data["external/token"] = `"tok"`
		s := newTestASMStore(fake)

		got, err := s.GetKey("external/token")
		require.NoError(t, err)
		assert.Equal(t, "tok", got)
	})

	t.Run("empty key rejected", func(t *testing.T) {
		s := newTestASMStore(newFakeSecretsManager())
		_, err := s.GetKey("")
		assert.ErrorIs(t, err, store.ErrEmptyKey)
	})

	t.Run("not found wrapped", func(t *testing.T) {
		s := newTestASMStore(newFakeSecretsManager())
		_, err := s.GetKey("missing")
		assert.ErrorIs(t, err, store.ErrGetSecret)
	})
}

func TestSecretsManagerStore_Get_NonJSONPassThrough(t *testing.T) {
	fake := newFakeSecretsManager()
	// A raw, non-JSON secret string is returned verbatim.
	fake.data["atmos/secrets/prod/api/RAW"] = "plain-not-json"
	s := newTestASMStore(fake)

	got, err := s.Get("prod", "api", "RAW")
	require.NoError(t, err)
	assert.Equal(t, "plain-not-json", got)
}

func TestSecretsManagerStore_Get_JSONStructuredRoundTrips(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake)

	require.NoError(t, s.Set("prod", "api", "CFG", map[string]any{"a": 1, "b": "x"}))
	got, err := s.Get("prod", "api", "CFG")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": float64(1), "b": "x"}, got)
}

func TestSecretsManagerStore_GetRawPreservesPayload(t *testing.T) {
	tests := []struct {
		name    string
		payload string
	}{
		{name: "JSON object", payload: `{"type":"service_account","enabled":true}`},
		{name: "plain text", payload: "example-token"},
		{name: "quoted string", payload: `"example-token"`},
		{name: "multiline", payload: "-----BEGIN PRIVATE KEY-----\nAAAA\nBBBB\n-----END PRIVATE KEY-----\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeSecretsManager()
			fake.data["atmos/secrets/prod/api/RAW"] = tt.payload

			got, err := newTestASMStore(fake).GetRaw("prod", "api", "RAW")
			require.NoError(t, err)
			assert.Equal(t, tt.payload, got)
		})
	}
}

func TestSecretsManagerStore_GetRaw_NilOutput(t *testing.T) {
	fake := newFakeSecretsManager()
	fake.nilOutputOnGet = true

	_, err := newTestASMStore(fake).GetRaw("prod", "api", "RAW")
	assert.ErrorIs(t, err, store.ErrGetSecret)
}

func TestSecretsManagerStore_Get_NilSecretString(t *testing.T) {
	fake := newFakeSecretsManager()
	fake.data["atmos/secrets/prod/api/K"] = "x"
	fake.nilStringOnGet = true
	s := newTestASMStore(fake)

	_, err := s.Get("prod", "api", "K")
	assert.ErrorIs(t, err, store.ErrGetSecret)
}

func TestSecretsManagerStore_Set_PutErrorNotNotFound(t *testing.T) {
	fake := newFakeSecretsManager()
	fake.putErr = errors.New("access denied")
	s := newTestASMStore(fake)

	err := s.Set("prod", "api", "K", "v")
	assert.ErrorIs(t, err, store.ErrSetSecret)
}

func TestSecretsManagerStore_Set_CreateErrorWrapped(t *testing.T) {
	// PutSecretValue returns ResourceNotFound (missing), then CreateSecret fails.
	fake := newFakeSecretsManager()
	fake.createErr = errors.New("quota exceeded")
	s := newTestASMStore(fake)

	err := s.Set("prod", "api", "K", "v")
	assert.ErrorIs(t, err, store.ErrSetSecret)
}

func TestSecretsManagerStore_Delete_ErrorWrapped(t *testing.T) {
	fake := newFakeSecretsManager()
	fake.data["atmos/secrets/prod/api/K"] = `"v"`
	fake.delErr = errors.New("access denied")
	s := newTestASMStore(fake)

	err := s.Delete("prod", "api", "K")
	assert.ErrorIs(t, err, store.ErrDeleteSecret)
}

func TestSecretsManagerStore_Has_OtherErrorPropagates(t *testing.T) {
	fake := newFakeSecretsManager()
	fake.describeErr = errors.New("throttled")
	s := newTestASMStore(fake)

	_, err := s.Has("prod", "api", "K")
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrGetSecret)
	assert.Zero(t, fake.getCalls, "Has must not call GetSecretValue (no decrypt) even on a non-not-found error")
}

func TestSecretsManagerStore_Has_EmptyKey(t *testing.T) {
	s := newTestASMStore(newFakeSecretsManager())
	_, err := s.Has("prod", "api", "")
	assert.ErrorIs(t, err, store.ErrEmptyKey)
}

func TestSecretsManagerStore_SetAuthContext(t *testing.T) {
	s := newTestASMStore(newFakeSecretsManager())
	s.SetAuthContext(nil, "aws/admin")
	assert.Equal(t, "aws/admin", s.identityName)
	s.SetAuthContext(nil, "")
	assert.Equal(t, "aws/admin", s.identityName)
}

func TestSecretsManagerStore_GetKey_StackDelimiterNotSet(t *testing.T) {
	s := &SecretsManagerStore{client: newFakeSecretsManager(), region: "us-east-1", stackDelimiter: nil}
	_, err := s.Get("prod", "api", "k")
	assert.ErrorIs(t, err, store.ErrGetKey)
}

// TestSecretsManagerStore_Keys proves Keys uses ListSecrets' server-side "name" prefix filter
// and strips the queried prefix (plus its separator) from each returned secret name. It also
// proves a same-level sibling that merely shares a character prefix (e.g. "prod/api-backup" for
// scope "prod/api") is excluded, since the server-side filter is a raw character-prefix match,
// not a path-segment-aware one.
func TestSecretsManagerStore_Keys(t *testing.T) {
	fake := newFakeSecretsManager()
	s := newTestASMStore(fake)

	require.NoError(t, s.Set("prod", "api", "API_KEY", "v1"))
	require.NoError(t, s.Set("prod", "api", "DB_PASSWORD", "v2"))
	require.NoError(t, s.Set("dev", "api", "API_KEY", "v3"))       // Different stack: excluded.
	require.NoError(t, s.Set("prod", "api-backup", "TOKEN", "v4")) // Sibling component: excluded.

	keys, err := s.Keys("prod", "api")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"API_KEY", "DB_PASSWORD"}, keys)
}

func TestSecretsManagerStore_Keys_Error(t *testing.T) {
	fake := newFakeSecretsManager()
	fake.listErr = assert.AnError
	s := newTestASMStore(fake)

	_, err := s.Keys("prod", "api")
	require.Error(t, err)
	assert.ErrorIs(t, err, store.ErrListSecrets)
}

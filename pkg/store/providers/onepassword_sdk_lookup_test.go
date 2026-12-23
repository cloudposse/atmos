package providers

import (
	"context"
	"errors"
	"testing"

	onepassword "github.com/1password/onepassword-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/store"
)

const (
	opVaultID = "abcdefghijklmnopqrstuvwxy1" // 26 lowercase base32 characters, like a real ID.
	opItemID  = "zyxwvutsrqponmlkjihgfedcb2"
)

func TestOPClientPool_SharesOneClientPerToken(t *testing.T) {
	var pool opClientPool

	first := pool.client("token-a")
	assert.Same(t, first, pool.client("token-a"), "the same token reuses the client and its cache")
	assert.NotSame(t, first, pool.client("token-b"), "a different token gets its own client")
	assert.Equal(t, "token-a", first.token)
}

func TestOPClientPool_ReplacesClientThatFailedToInitialize(t *testing.T) {
	var pool opClientPool

	failed := pool.client("token-a")
	failed.failed.Store(true) // As get does when onepassword.NewClient fails.

	retry := pool.client("token-a")
	assert.NotSame(t, failed, retry, "a later store gets a fresh initialization attempt")
	assert.Same(t, retry, pool.client("token-a"), "the replacement is shared while it works")
}

func TestOPClientPool_KeyIsPerProcessHMAC(t *testing.T) {
	var a, b opClientPool
	keyA, ok := a.keyFor("secret-token")
	require.True(t, ok)
	keyB, ok := b.keyFor("secret-token")
	require.True(t, ok)

	assert.NotContains(t, keyA, "secret-token", "the key never holds the token")
	assert.Len(t, keyA, 64, "an HMAC-SHA-512 digest")
	assert.NotEqual(t, keyA, keyB, "each pool's random key gives a different digest for the same token")
	again, _ := a.keyFor("secret-token")
	assert.Equal(t, keyA, again, "the digest is stable within one pool")
}

func TestNewOnePasswordClient_ServiceAccountUsesSharedPool(t *testing.T) {
	t.Setenv("OP_CONNECT_HOST", "")
	t.Setenv("OP_CONNECT_TOKEN", "")
	opts := &OnePasswordStoreOptions{Mode: opModeServiceAccount, Token: "pool-test-token"}
	first, err := newOnePasswordClient(opts)
	require.NoError(t, err)
	second, err := newOnePasswordClient(opts)
	require.NoError(t, err)
	assert.Same(t, first, second, "two registries built with one token share the client")
}

// newLookupFake returns a fake with vault "Shared" (v1) holding item "Datadog" (i1).
func newLookupFake() *fakeOPSDK {
	fake := newFakeOPSDK()
	fake.seedVaultItem(concealed("api_key", "dd-api"), concealed("app_key", "dd-app"))
	return fake
}

func TestSDKClient_ExistsCachesLookups(t *testing.T) {
	fake := newLookupFake()
	client := newTestSDKClient(fake)
	ctx := context.Background()

	for _, ref := range []string{refAPIKey, refAppKey, refAPIKey, refAbsent, refAppKey} {
		_, err := client.Exists(ctx, ref)
		require.NoError(t, err)
	}
	exists, err := client.Exists(ctx, refAppKey)
	require.NoError(t, err)
	assert.True(t, exists)
	missing, err := client.Exists(ctx, refAbsent)
	require.NoError(t, err)
	assert.False(t, missing)

	assert.Equal(t, 1, fake.listVaultsCalls)
	assert.Equal(t, 1, fake.listItemsCalls)
	assert.Equal(t, 1, fake.getCalls)
	assert.Zero(t, fake.resolveCalls+fake.resolveAllCalls, "existence checks never resolve values")
}

func TestSDKClient_LookupCacheHoldsNoValues(t *testing.T) {
	client := newTestSDKClient(newLookupFake())
	_, err := client.Exists(context.Background(), refAPIKey)
	require.NoError(t, err)

	fields, ok := client.lookups.itemFields(opItemLoc{vaultID: "v1", itemID: "i1"})
	require.True(t, ok)
	assert.Equal(t, []opFieldMeta{{title: "api_key"}, {title: "app_key"}}, fields)
}

func TestSDKClient_WritesResetLookupCache(t *testing.T) {
	fake := newLookupFake()
	client := newTestSDKClient(fake)
	ctx := context.Background()

	_, err := client.Exists(ctx, refAPIKey)
	require.NoError(t, err)
	require.NoError(t, client.Set(ctx, "op://Shared/Datadog/new_field", "v"))
	exists, err := client.Exists(ctx, "op://Shared/Datadog/new_field")
	require.NoError(t, err)
	assert.True(t, exists, "a field added by Set is seen by the next Exists")

	require.NoError(t, client.Delete(ctx, "op://Shared/Datadog/new_field"))
	exists, err = client.Exists(ctx, "op://Shared/Datadog/new_field")
	require.NoError(t, err)
	assert.False(t, exists, "a field removed by Delete is gone for the next Exists")
}

func TestLooksLikeOPID(t *testing.T) {
	assert.True(t, looksLikeOPID(opVaultID))
	assert.False(t, looksLikeOPID("Shared"))
	assert.False(t, looksLikeOPID("ABCDEFGHIJKLMNOPQRSTUVWXY1"), "IDs are lowercase")
	assert.False(t, looksLikeOPID("abcdefghijklmnopqrstuvwxy-"))
	assert.False(t, looksLikeOPID(opVaultID+"z"))
}

func TestSDKClient_ExistsByIDSkipsLists(t *testing.T) {
	fake := newFakeOPSDK()
	fake.store[fake.key(opVaultID, opItemID)] = onepassword.Item{ID: opItemID, VaultID: opVaultID, Fields: []onepassword.ItemField{concealed("token", "x")}}
	client := newTestSDKClient(fake)

	exists, err := client.Exists(context.Background(), "op://"+opVaultID+"/"+opItemID+"/token")
	require.NoError(t, err)
	assert.True(t, exists)
	assert.Zero(t, fake.listVaultsCalls+fake.listItemsCalls, "IDs need no list request")
	assert.Equal(t, 1, fake.getCalls)
}

func TestSDKClient_ExistsIDShapedTitleFallsBack(t *testing.T) {
	// A vault whose title has the shape of an ID: the ID lookup misses, then the title is found.
	fake := newFakeOPSDK()
	fake.vaults = []onepassword.VaultOverview{{ID: "v1", Title: opVaultID}}
	fake.items["v1"] = []onepassword.ItemOverview{{ID: "i1", Title: "Datadog", VaultID: "v1"}}
	fake.store[fake.key("v1", "i1")] = onepassword.Item{ID: "i1", VaultID: "v1", Fields: []onepassword.ItemField{concealed("api_key", "x")}}
	client := newTestSDKClient(fake)

	exists, err := client.Exists(context.Background(), "op://"+opVaultID+"/Datadog/api_key")
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestSDKClient_PrefetchExistsOneRequestPerVault(t *testing.T) {
	fake := newLookupFake()
	fake.items["v1"] = append(fake.items["v1"], onepassword.ItemOverview{ID: "i2", Title: "Postgres", VaultID: "v1"})
	fake.store[fake.key("v1", "i2")] = onepassword.Item{ID: "i2", VaultID: "v1", Fields: []onepassword.ItemField{concealed("password", "pg")}}
	client := newTestSDKClient(fake)
	ctx := context.Background()
	refs := []string{refAPIKey, refAppKey, refDBPass, refAbsent, "op://Shared/Unknown/field", "not-a-reference"}

	require.NoError(t, client.PrefetchExists(ctx, refs))
	assert.Equal(t, 1, fake.getItemsCalls, "both items of the vault in one request")
	assert.ElementsMatch(t, []string{"i1", "i2"}, fake.lastGetItems)

	want := map[string]bool{refAPIKey: true, refAppKey: true, refDBPass: true, refAbsent: false, "op://Shared/Unknown/field": false}
	for ref, expected := range want {
		exists, err := client.Exists(ctx, ref)
		require.NoError(t, err)
		assert.Equal(t, expected, exists, ref)
	}
	assert.Equal(t, 1, fake.listVaultsCalls)
	assert.Equal(t, 1, fake.listItemsCalls)
	assert.Zero(t, fake.getCalls, "every Exists is served from the prefetched items")

	require.NoError(t, client.PrefetchExists(ctx, refs))
	assert.Equal(t, 1, fake.getItemsCalls, "a second prefetch of cached items makes no request")
}

func TestSDKClient_PrefetchExistsFailure(t *testing.T) {
	fake := newLookupFake()
	fake.listVaultsErr = errors.New("rate limited")
	client := newTestSDKClient(fake)
	require.EqualError(t, client.PrefetchExists(context.Background(), []string{refAPIKey}), "rate limited")

	fake = newLookupFake()
	fake.getErr = errors.New("rate limited")
	client = newTestSDKClient(fake)
	require.EqualError(t, client.PrefetchExists(context.Background(), []string{refAPIKey}), "rate limited")
}

func TestOnePasswordStore_PrefetchStatus(t *testing.T) {
	fake := newLookupFake()
	s := newTestOPStore(newTestSDKClient(fake), "Shared")

	require.NoError(t, s.PrefetchStatus([]store.KeyRef{{Key: "Datadog/api_key"}, {Key: "Datadog/app_key"}, {Key: "{{ .missing }}"}}))
	for _, key := range []string{"Datadog/api_key", "Datadog/app_key"} {
		has, err := s.Has("", "", key)
		require.NoError(t, err)
		assert.True(t, has, key)
	}
	assert.Equal(t, 1, fake.getItemsCalls)
	assert.Zero(t, fake.getCalls)
	assert.Zero(t, fake.resolveCalls+fake.resolveAllCalls, "status checks never resolve values")
}

func TestOnePasswordStore_PrefetchStatusErrorsAndFallback(t *testing.T) {
	fake := newLookupFake()
	fake.listVaultsErr = errors.New("rate limited")
	err := newTestOPStore(newTestSDKClient(fake), "").PrefetchStatus([]store.KeyRef{{Key: refAPIKey}})
	require.ErrorIs(t, err, store.ErrOnePasswordResolve)

	// A client without batch existence (Connect, fakes) does nothing.
	s := newTestOPStore(newFakeOPClient(map[string]string{refAPIKey: "x"}), "")
	require.NoError(t, s.PrefetchStatus([]store.KeyRef{{Key: refAPIKey}}))
	_, connectBatches := onePasswordClient(&connectClient{}).(onePasswordBatchStatusClient)
	assert.False(t, connectBatches)
}

func TestSDKClient_ExistsSSHKeyAttributes(t *testing.T) {
	sshKey := onepassword.ItemField{ID: "private_key", Title: "private key", FieldType: onepassword.ItemFieldTypeSSHKey, Value: "-----BEGIN"}
	tests := []struct {
		name   string
		fields []onepassword.ItemField
		field  string
		want   bool
	}{
		{name: "public_key", fields: []onepassword.ItemField{sshKey}, field: "public_key", want: true},
		{name: "fingerprint", fields: []onepassword.ItemField{sshKey}, field: "fingerprint", want: true},
		{name: "key_type", fields: []onepassword.ItemField{sshKey}, field: "key_type", want: true},
		{name: "mixed case", fields: []onepassword.ItemField{sshKey}, field: "Public_Key", want: true},
		{name: "no SSH key field", fields: []onepassword.ItemField{concealed("password", "x")}, field: "public_key", want: false},
		{name: "unrelated name", fields: []onepassword.ItemField{sshKey}, field: "passphrase", want: false},
		{name: "the key field itself", fields: []onepassword.ItemField{sshKey}, field: "private key", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeOPSDK()
			fake.seedVaultItem(tt.fields...)
			exists, err := newTestSDKClient(fake).Exists(context.Background(), "op://Shared/Datadog/"+tt.field)
			require.NoError(t, err)
			assert.Equal(t, tt.want, exists)
		})
	}
}

func TestSDKClient_PrefetchExistsKeepsSSHKeyAttributes(t *testing.T) {
	fake := newFakeOPSDK()
	fake.seedVaultItem(onepassword.ItemField{ID: "private_key", FieldType: onepassword.ItemFieldTypeSSHKey, Value: "-----BEGIN"})
	client := newTestSDKClient(fake)
	ctx := context.Background()
	ref := "op://Shared/Datadog/public_key"

	require.NoError(t, client.PrefetchExists(ctx, []string{ref}))
	exists, err := client.Exists(ctx, ref)
	require.NoError(t, err)
	assert.True(t, exists)
	assert.Zero(t, fake.getCalls)
	fields, _ := client.lookups.itemFields(opItemLoc{vaultID: "v1", itemID: "i1"})
	assert.Equal(t, []opFieldMeta{{id: "private_key", sshKey: true}}, fields, "only the field type is cached, never the key")
}

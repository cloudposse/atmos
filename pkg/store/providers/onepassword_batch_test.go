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
	refAPIKey = "op://Shared/Datadog/api_key"
	refAppKey = "op://Shared/Datadog/app_key"
	refDBPass = "op://Shared/Postgres/password"
	refAbsent = "op://Shared/Datadog/missing"
)

func TestSplitResolveAllResponses(t *testing.T) {
	type resp = onepassword.Response[onepassword.ResolvedReference, onepassword.ResolveReferenceError]
	refErr := func(kind onepassword.ResolveReferenceErrorTypes) *onepassword.ResolveReferenceError {
		return &onepassword.ResolveReferenceError{Type: kind}
	}
	values, errs := splitResolveAllResponses(map[string]resp{
		"op://v/i/ok":       {Content: &onepassword.ResolvedReference{Secret: "s3cret"}},
		"op://v/i/field":    {Error: refErr(onepassword.ResolveReferenceErrorTypeVariantFieldNotFound)},
		"op://v/item/f":     {Error: refErr(onepassword.ResolveReferenceErrorTypeVariantItemNotFound)},
		"op://vault/i/f":    {Error: refErr(onepassword.ResolveReferenceErrorTypeVariantVaultNotFound)},
		"op://v/i/s/f":      {Error: refErr(onepassword.ResolveReferenceErrorTypeVariantNoMatchingSections)},
		"op://v/i/ambiguos": {Error: refErr(onepassword.ResolveReferenceErrorTypeVariantTooManyItems)},
		"op://v/i/empty":    {},
	})

	assert.Equal(t, map[string]string{"op://v/i/ok": "s3cret"}, values)
	require.Len(t, errs, 6)
	for _, ref := range []string{"op://v/i/field", "op://v/item/f", "op://vault/i/f", "op://v/i/s/f"} {
		assert.ErrorIs(t, errs[ref], store.ErrOnePasswordNotFound, ref)
	}
	for _, ref := range []string{"op://v/i/ambiguos", "op://v/i/empty"} {
		assert.ErrorIs(t, errs[ref], store.ErrOnePasswordBatchReference, ref)
		assert.NotErrorIs(t, errs[ref], store.ErrOnePasswordNotFound, ref)
	}
}

func newBatchFake() *fakeOPSDK {
	fake := newFakeOPSDK()
	fake.resolveVal[refAPIKey] = "dd-api"
	fake.resolveVal[refAppKey] = "dd-app"
	fake.resolveVal[refDBPass] = "pg-pass"
	return fake
}

func TestSDKClient_PrefetchResolvesAllInOneCall(t *testing.T) {
	fake := newBatchFake()
	client := newTestSDKClient(fake)
	ctx := context.Background()

	require.NoError(t, client.Prefetch(ctx, []string{refAPIKey, refAppKey, refDBPass, refAPIKey}))

	assert.Equal(t, 1, fake.resolveAllCalls)
	assert.Equal(t, []string{refAPIKey, refAppKey, refDBPass}, fake.lastResolveAll, "duplicates are sent once")
	for ref, want := range map[string]string{refAPIKey: "dd-api", refAppKey: "dd-app", refDBPass: "pg-pass"} {
		got, err := client.Resolve(ctx, ref)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	assert.Equal(t, 0, fake.resolveCalls, "prefetched references are served from the cache")
}

func TestSDKClient_PrefetchSkipsCachedReferences(t *testing.T) {
	fake := newBatchFake()
	client := newTestSDKClient(fake)
	ctx := context.Background()

	_, err := client.Resolve(ctx, refAPIKey)
	require.NoError(t, err)
	require.NoError(t, client.Prefetch(ctx, []string{refAPIKey, refAppKey}))
	assert.Equal(t, []string{refAppKey}, fake.lastResolveAll)

	require.NoError(t, client.Prefetch(ctx, []string{refAPIKey, refAppKey}))
	assert.Equal(t, 2, fake.resolveAllCalls, "one single lookup, one batch, and a fully cached batch makes no request")
}

func TestSDKClient_PrefetchPerReferenceNotFound(t *testing.T) {
	fake := newBatchFake()
	client := newTestSDKClient(fake)
	ctx := context.Background()

	require.NoError(t, client.Prefetch(ctx, []string{refAPIKey, refAbsent}))

	_, err := client.Resolve(ctx, refAbsent)
	require.ErrorIs(t, err, store.ErrOnePasswordNotFound)
	got, err := client.Resolve(ctx, refAPIKey)
	require.NoError(t, err)
	assert.Equal(t, "dd-api", got, "a missing sibling does not fail the rest of the batch")
	assert.Equal(t, 0, fake.resolveCalls, "the not-found result is cached")
}

func TestSDKClient_PrefetchOtherErrorFallsBackToResolve(t *testing.T) {
	fake := newBatchFake()
	fake.resolveAllRefErr = map[string]error{refAppKey: errors.New("tooManyItems")}
	client := newTestSDKClient(fake)
	ctx := context.Background()

	require.NoError(t, client.Prefetch(ctx, []string{refAPIKey, refAppKey}))
	fake.resolveErr = errors.New("more than one item matched")

	_, err := client.Resolve(ctx, refAppKey)
	require.EqualError(t, err, "more than one item matched", "the single lookup reports today's error")
	assert.Equal(t, 1, fake.resolveCalls)
}

func TestSDKClient_PrefetchRequestFailure(t *testing.T) {
	fake := newBatchFake()
	fake.resolveAllErr = errors.New("rate limited")
	client := newTestSDKClient(fake)
	ctx := context.Background()

	require.EqualError(t, client.Prefetch(ctx, []string{refAPIKey}), "rate limited")

	got, err := client.Resolve(ctx, refAPIKey)
	require.NoError(t, err)
	assert.Equal(t, "dd-api", got)
	assert.Equal(t, 1, fake.resolveCalls, "a failed batch leaves the reference for a single lookup")
}

func TestSDKClient_PrefetchEmpty(t *testing.T) {
	fake := newBatchFake()
	require.NoError(t, newTestSDKClient(fake).Prefetch(context.Background(), nil))
	assert.Equal(t, 0, fake.resolveAllCalls)
}

func TestSDKClient_ResolveCachesPerReference(t *testing.T) {
	fake := newBatchFake()
	client := newTestSDKClient(fake)
	ctx := context.Background()

	for range 2 {
		got, err := client.Resolve(ctx, refAPIKey)
		require.NoError(t, err)
		assert.Equal(t, "dd-api", got)
	}
	for range 2 {
		_, err := client.Resolve(ctx, refAbsent)
		require.ErrorIs(t, err, store.ErrOnePasswordNotFound)
	}
	assert.Equal(t, 2, fake.resolveAllCalls, "each reference reaches the SDK once")
	assert.Equal(t, 0, fake.resolveCalls, "single lookups use the cheaper one-reference ResolveAll")
}

func TestSDKClient_ResolveTOTPIsNeverCached(t *testing.T) {
	fake := newBatchFake()
	const refTOTP = "op://vault/item/code?attribute=totp"
	client := newTestSDKClient(fake)
	ctx := context.Background()

	fake.resolveVal[refTOTP] = "123456"
	got, err := client.Resolve(ctx, refTOTP)
	require.NoError(t, err)
	assert.Equal(t, "123456", got)

	// The code expires between reads: the next read must ask the SDK, not replay the old code.
	fake.resolveVal[refTOTP] = "654321"
	got, err = client.Resolve(ctx, refTOTP)
	require.NoError(t, err)
	assert.Equal(t, "654321", got)

	// A batch never carries a TOTP reference.
	require.NoError(t, client.Prefetch(ctx, []string{refTOTP, refAPIKey}))
	assert.Equal(t, []string{refAPIKey}, fake.lastResolveAll)

	assert.Equal(t, 2, fake.resolveCalls, "each TOTP read is its own Resolve")
	assert.Equal(t, 1, fake.resolveAllCalls, "only the ordinary reference is batched")
}

func TestSDKClient_ResolveOTPSpellingIsNeverCached(t *testing.T) {
	fake := newBatchFake()
	// `attribute=otp` is the other documented spelling of the one-time code.
	const refOTP = "op://vault/item/code?attribute=otp"
	client := newTestSDKClient(fake)
	ctx := context.Background()

	fake.resolveVal[refOTP] = "111111"
	got, err := client.Resolve(ctx, refOTP)
	require.NoError(t, err)
	assert.Equal(t, "111111", got)

	fake.resolveVal[refOTP] = "222222"
	got, err = client.Resolve(ctx, refOTP)
	require.NoError(t, err)
	assert.Equal(t, "222222", got, "the second read returns the new code, not a cached one")

	require.NoError(t, client.Prefetch(ctx, []string{refOTP}))
	assert.Empty(t, fake.lastResolveAll, "an otp reference is not batched")
	assert.Equal(t, 2, fake.resolveCalls)
}

func TestSDKClient_ResolveDoesNotCacheTransportErrors(t *testing.T) {
	fake := newBatchFake()
	fake.resolveErr = errors.New("connection reset")
	client := newTestSDKClient(fake)
	ctx := context.Background()

	_, err := client.Resolve(ctx, refAPIKey)
	require.Error(t, err)
	fake.resolveErr = nil
	got, err := client.Resolve(ctx, refAPIKey)
	require.NoError(t, err)
	assert.Equal(t, "dd-api", got)
	assert.Equal(t, 2, fake.resolveAllCalls)
	assert.Equal(t, 1, fake.resolveCalls, "only the failed batch falls back to Resolve")
}

func TestSDKClient_SetAndDeleteEvictCache(t *testing.T) {
	fake := newBatchFake()
	fake.seedVaultItem(concealed("api_key", "dd-api"))
	client := newTestSDKClient(fake)
	ctx := context.Background()

	_, err := client.Resolve(ctx, refAPIKey)
	require.NoError(t, err)
	require.NoError(t, client.Set(ctx, refAPIKey, "rotated"))
	fake.resolveVal[refAPIKey] = "rotated"
	got, err := client.Resolve(ctx, refAPIKey)
	require.NoError(t, err)
	assert.Equal(t, "rotated", got, "Set drops the cached value")

	require.NoError(t, client.Delete(ctx, refAPIKey))
	delete(fake.resolveVal, refAPIKey)
	_, err = client.Resolve(ctx, refAPIKey)
	require.ErrorIs(t, err, store.ErrOnePasswordNotFound, "Delete drops the cached value")
	assert.Equal(t, 3, fake.resolveAllCalls)
}

// TestSDKClient_WritesEvictOtherSpellings checks that a write through one reference also drops
// the cached value of another reference to the same field (by ID instead of title).
func TestSDKClient_WritesEvictOtherSpellings(t *testing.T) {
	const byID = "op://Shared/Datadog/fieldid0000000000000000000"
	fake := newBatchFake()
	fake.seedVaultItem(concealed("api_key", "dd-api"))
	fake.resolveVal[byID] = "dd-api"
	client := newTestSDKClient(fake)
	ctx := context.Background()

	_, err := client.Resolve(ctx, byID)
	require.NoError(t, err)
	require.NoError(t, client.Set(ctx, refAPIKey, "rotated"))
	fake.resolveVal[byID] = "rotated"

	got, err := client.Resolve(ctx, byID)
	require.NoError(t, err)
	assert.Equal(t, "rotated", got, "Set through the title drops the value cached by ID")
}

func TestOnePasswordStore_PrefetchWithSDKClient(t *testing.T) {
	fake := newBatchFake()
	fake.resolveVal["op://Shared/dev-api/token"] = "dev-token"
	s := newTestOPStore(newTestSDKClient(fake), "Shared")

	err := s.Prefetch([]store.KeyRef{
		{Stack: "dev", Component: "api", Key: "{{ .atmos_stack }}-{{ .atmos_component }}/token"},
		{Key: refAPIKey},
		{Key: "{{ .missing }}"}, // Fails to render: skipped, Get reports it.
	})
	require.NoError(t, err)
	assert.Equal(t, 1, fake.resolveAllCalls)
	assert.Equal(t, []string{"op://Shared/dev-api/token", refAPIKey}, fake.lastResolveAll)

	got, err := s.Get("dev", "api", "{{ .atmos_stack }}-{{ .atmos_component }}/token")
	require.NoError(t, err)
	assert.Equal(t, "dev-token", got)
	assert.Equal(t, 0, fake.resolveCalls)
}

func TestOnePasswordStore_PrefetchWrapsRequestFailure(t *testing.T) {
	fake := newBatchFake()
	fake.resolveAllErr = errors.New("rate limited")
	s := newTestOPStore(newTestSDKClient(fake), "")

	err := s.Prefetch([]store.KeyRef{{Key: refAPIKey}})
	require.ErrorIs(t, err, store.ErrOnePasswordResolve)
}

func TestOnePasswordStore_PrefetchWithoutBatchingClient(t *testing.T) {
	// The Connect client and test fakes do not batch: Prefetch is a no-op and Get resolves
	// one reference at a time, as before.
	var _ onePasswordBatchClient = (*sdkClient)(nil)
	_, connectBatches := onePasswordClient(&connectClient{}).(onePasswordBatchClient)
	require.False(t, connectBatches, "Connect must keep resolving one reference at a time")

	fake := newFakeOPClient(map[string]string{refAPIKey: "dd-api"})
	s := newTestOPStore(fake, "")
	require.NoError(t, s.Prefetch([]store.KeyRef{{Key: refAPIKey}}))
	got, err := s.Get("", "", refAPIKey)
	require.NoError(t, err)
	assert.Equal(t, "dd-api", got)
}

func TestOnePasswordStore_PrefetchNoCredentials(t *testing.T) {
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "")
	t.Setenv("OP_CONNECT_HOST", "")
	t.Setenv("OP_CONNECT_TOKEN", "")
	s, err := NewOnePasswordStore(&OnePasswordStoreOptions{})
	require.NoError(t, err)
	err = s.(store.BatchResolver).Prefetch([]store.KeyRef{{Key: refAPIKey}})
	require.ErrorIs(t, err, store.ErrOnePasswordNoAuth)
}

package deferred

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// cacheTestStore is an identity-aware store that reports its binding, like the AWS SSM
// store. It counts reads per request and stores written values; onGet runs inside a read
// so a test can rebind the store mid-read.
type cacheTestStore struct {
	identity string
	resolver store.AuthContextResolver
	reads    map[string]int
	written  map[string]any
	err      error
	empty    bool
	onGet    func(*cacheTestStore)
}

func newCacheTestStore() *cacheTestStore {
	return &cacheTestStore{identity: "audit", reads: map[string]int{}, written: map[string]any{}}
}

func (s *cacheTestStore) read(request string) (any, error) {
	s.reads[request]++
	if s.onGet != nil {
		s.onGet(s)
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.empty {
		return nil, nil
	}
	if value, ok := s.written[request]; ok {
		return value, nil
	}
	return request + "@" + s.identity, nil
}

func (s *cacheTestStore) Set(stack, component, key string, value any) error {
	s.written[stack+"/"+component+"/"+key] = value
	return nil
}

func (s *cacheTestStore) Get(stack, component, key string) (any, error) {
	return s.read(stack + "/" + component + "/" + key)
}
func (s *cacheTestStore) GetKey(key string) (any, error) { return s.read("key:" + key) }
func (s *cacheTestStore) SetAuthContext(resolver store.AuthContextResolver, identityName string) {
	s.resolver = resolver
	if identityName != "" {
		s.identity = identityName
	}
}

func (s *cacheTestStore) ResetAuthContext()                       { s.identity, s.resolver = "", nil }
func (s *cacheTestStore) IdentityName() string                    { return s.identity }
func (s *cacheTestStore) AuthResolver() store.AuthContextResolver { return s.resolver }

func (s *cacheTestStore) total() int {
	n := 0
	for _, count := range s.reads {
		n += count
	}
	return n
}

// unboundCacheTestStore is identity-aware but cannot report its binding.
type unboundCacheTestStore struct{ reads int }

func (s *unboundCacheTestStore) Set(_, _, _ string, _ any) error { return nil }
func (s *unboundCacheTestStore) Get(_, _, _ string) (any, error) {
	s.reads++
	return "value", nil
}

func (s *unboundCacheTestStore) GetKey(_ string) (any, error)                     { return nil, nil }
func (s *unboundCacheTestStore) SetAuthContext(store.AuthContextResolver, string) {}
func (s *unboundCacheTestStore) ResetAuthContext()                                {}

func cacheTestConfig(backend store.Store) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{Stores: store.StoreRegistry{"remote": backend}}
}

var accountMap = StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"}

func TestStoreReadsAreCachedPerBoundIdentity(t *testing.T) {
	backend := newCacheTestStore()
	ac := cacheTestConfig(backend)

	for range 50 {
		value, err := ReadStore(ac, "!store remote global account-map full", "dev", nil)
		require.NoError(t, err)
		require.Equal(t, "global/account-map/full@audit", value)
		value, err = LookupStore(ac, nil, accountMap)
		require.NoError(t, err)
		require.Equal(t, "global/account-map/full@audit", value)
	}
	require.Equal(t, 1, backend.total(), "!store and atmos.Store share one read per binding")

	backend.SetAuthContext(nil, "logs")
	for range 50 {
		value, err := ReadStore(ac, "!store remote global account-map full", "dev", nil)
		require.NoError(t, err)
		require.Equal(t, "global/account-map/full@logs", value, "a value read under another identity is never returned")
	}
	require.Equal(t, 2, backend.total())
}

func TestStoreReadCacheSeparatesResolversForOneIdentity(t *testing.T) {
	ctrl := gomock.NewController(t)
	backend := newCacheTestStore()
	ac := cacheTestConfig(backend)

	backend.SetAuthContext(store.NewMockAuthContextResolver(ctrl), "")
	_, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	_, err = LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, 1, backend.total())

	// Same identity name, new resolver (as when Terraform rebinds the registry): the value
	// read under the first resolver must not be reused.
	backend.SetAuthContext(store.NewMockAuthContextResolver(ctrl), "")
	_, err = LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, 2, backend.total())
}

func TestStoreGetReadsAreCached(t *testing.T) {
	backend := newCacheTestStore()
	ac := cacheTestConfig(backend)

	for range 10 {
		value, err := ReadStore(ac, "!store.get remote /org/account-map", "dev", nil)
		require.NoError(t, err)
		require.Equal(t, "key:/org/account-map@audit", value)
	}
	require.Equal(t, 1, backend.total())
}

func TestStoreReadCacheKeepsRequestsDistinct(t *testing.T) {
	backend := newCacheTestStore()
	ac := cacheTestConfig(backend)

	// Joined with "-", these two requests would produce the same string.
	first, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	second, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global-account", Component: "map", Key: "full"})
	require.NoError(t, err)

	require.Equal(t, "global/account-map/full@audit", first)
	require.Equal(t, "global-account/map/full@audit", second)
	require.Equal(t, 2, backend.total())
}

func TestStoreReadCacheSeparatesAuthConfigurations(t *testing.T) {
	backend := newCacheTestStore()
	ac := cacheTestConfig(backend)
	ac.Auth = schema.AuthConfig{Identities: map[string]schema.Identity{"audit": {Kind: "aws/user"}}}

	_, err := ReadStore(ac, "!store remote global account-map full", "dev", nil)
	require.NoError(t, err)

	// Same identity name, different definition: the cached value must not be reused.
	ac.Auth = schema.AuthConfig{Identities: map[string]schema.Identity{"audit": {Kind: "aws/assume-role"}}}
	_, err = ReadStore(ac, "!store remote global account-map full", "dev", nil)
	require.NoError(t, err)

	require.Equal(t, 2, backend.total())
}

func TestStoreReadAfterWriteReturnsWrittenValue(t *testing.T) {
	backend := newCacheTestStore()
	ac := cacheTestConfig(backend)
	service := store.NewService(nil, ac.Stores, store.WithOperationRunner(func(_ string, operation func() (any, error)) (any, error) {
		return operation()
	}))

	value, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, "global/account-map/full@audit", value)

	require.NoError(t, service.Set("remote", "global", "account-map", "full", "updated"))
	value, err = LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, "updated", value, "a write through the service drops cached reads")

	// Writers that call the backend directly (hooks, workflow steps) report the write.
	require.NoError(t, backend.Set("global", "account-map", "full", "from-hook"))
	store.NotifyWrite(backend)
	value, err = LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, "from-hook", value)
}

func TestStoreReadCacheSkipsReadsOverlappingAWrite(t *testing.T) {
	backend := newCacheTestStore()
	backend.onGet = func(s *cacheTestStore) {
		if s.total() == 1 {
			store.NotifyWrite(s)
		}
	}
	ac := cacheTestConfig(backend)

	_, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	_, err = LookupStore(ac, nil, accountMap)
	require.NoError(t, err)

	require.Equal(t, 2, backend.total(), "a value read while the store was written is not cached")
}

func TestStoreReadCacheSkipsErrorsAndEmptyValues(t *testing.T) {
	failing := newCacheTestStore()
	failing.err = errors.New("read failed")
	ac := cacheTestConfig(failing)
	for range 3 {
		_, err := LookupStore(ac, nil, accountMap)
		require.Error(t, err)
	}
	require.Equal(t, 3, failing.total())

	empty := newCacheTestStore()
	empty.empty = true
	ac = cacheTestConfig(empty)
	for range 3 {
		_, err := LookupStore(ac, nil, accountMap)
		require.NoError(t, err)
	}
	require.Equal(t, 3, empty.total())
}

func TestStoreReadCacheSkipsReadsDuringRebind(t *testing.T) {
	backend := newCacheTestStore()
	backend.onGet = func(s *cacheTestStore) {
		if s.total() == 1 {
			s.identity = "logs"
		}
	}
	ac := cacheTestConfig(backend)

	_, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	backend.identity = "audit"
	_, err = LookupStore(ac, nil, accountMap)
	require.NoError(t, err)

	require.Equal(t, 2, backend.total(), "a value read while the binding changed is not cached")
}

func TestStoreReadCacheReturnsIndependentCopies(t *testing.T) {
	backend := newCacheTestStore()
	backend.written["global/account-map/full"] = map[string]any{"audit": "111", "tags": []any{"a"}}
	ac := cacheTestConfig(backend)

	first, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	// A template changing the value it received (e.g. Sprig `set`) must not change the cache.
	first.(map[string]any)["audit"] = "changed"
	first.(map[string]any)["tags"].([]any)[0] = "changed"

	second, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"audit": "111", "tags": []any{"a"}}, second)
	second.(map[string]any)["audit"] = "changed again"

	third, err := LookupStore(ac, nil, accountMap)
	require.NoError(t, err)
	require.Equal(t, "111", third.(map[string]any)["audit"], "each cache hit gets its own copy")
	require.Equal(t, 1, backend.total())
}

func TestStoreReadCacheSkipsStoresWithoutBinding(t *testing.T) {
	backend := &unboundCacheTestStore{}
	ac := cacheTestConfig(backend)
	for range 3 {
		_, err := LookupStore(ac, nil, accountMap)
		require.NoError(t, err)
	}
	require.Equal(t, 3, backend.reads)
}

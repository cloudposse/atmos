package deferred

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// cacheTestStore is an identity-aware store that reports its bound identity, like the
// AWS SSM store. It counts reads per request; onGet runs inside a read so a test can
// rebind the store mid-read.
type cacheTestStore struct {
	identity string
	reads    map[string]int
	err      error
	empty    bool
	onGet    func(*cacheTestStore)
}

func newCacheTestStore(identity string) *cacheTestStore {
	return &cacheTestStore{identity: identity, reads: map[string]int{}}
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
	return request + "@" + s.identity, nil
}

func (s *cacheTestStore) Set(_, _, _ string, _ any) error { return nil }
func (s *cacheTestStore) Get(stack, component, key string) (any, error) {
	return s.read(stack + "/" + component + "/" + key)
}
func (s *cacheTestStore) GetKey(key string) (any, error) { return s.read("key:" + key) }
func (s *cacheTestStore) SetAuthContext(_ store.AuthContextResolver, identityName string) {
	s.identity = identityName
}
func (s *cacheTestStore) ResetAuthContext()    { s.identity = "" }
func (s *cacheTestStore) IdentityName() string { return s.identity }

func (s *cacheTestStore) total() int {
	n := 0
	for _, count := range s.reads {
		n += count
	}
	return n
}

// unnamedCacheTestStore is identity-aware but cannot report its binding.
type unnamedCacheTestStore struct{ reads int }

func (s *unnamedCacheTestStore) Set(_, _, _ string, _ any) error { return nil }
func (s *unnamedCacheTestStore) Get(_, _, _ string) (any, error) {
	s.reads++
	return "value", nil
}
func (s *unnamedCacheTestStore) GetKey(_ string) (any, error)                     { return nil, nil }
func (s *unnamedCacheTestStore) SetAuthContext(store.AuthContextResolver, string) {}
func (s *unnamedCacheTestStore) ResetAuthContext()                                {}

func cacheTestConfig(backend store.Store) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{Stores: store.StoreRegistry{"remote": backend}}
}

func TestStoreReadsAreCachedPerBoundIdentity(t *testing.T) {
	backend := newCacheTestStore("audit")
	ac := cacheTestConfig(backend)

	for range 50 {
		value, err := ReadStore(ac, "!store remote global account-map full", "dev", nil)
		require.NoError(t, err)
		require.Equal(t, "global/account-map/full@audit", value)
		value, err = LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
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

func TestStoreGetReadsAreCached(t *testing.T) {
	backend := newCacheTestStore("audit")
	ac := cacheTestConfig(backend)

	for range 10 {
		value, err := ReadStore(ac, "!store.get remote /org/account-map", "dev", nil)
		require.NoError(t, err)
		require.Equal(t, "key:/org/account-map@audit", value)
	}
	require.Equal(t, 1, backend.total())
}

func TestStoreReadCacheKeepsRequestsDistinct(t *testing.T) {
	backend := newCacheTestStore("audit")
	ac := cacheTestConfig(backend)

	// Joined with "-", these two requests would produce the same string.
	first, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
	require.NoError(t, err)
	second, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global-account", Component: "map", Key: "full"})
	require.NoError(t, err)

	require.Equal(t, "global/account-map/full@audit", first)
	require.Equal(t, "global-account/map/full@audit", second)
	require.Equal(t, 2, backend.total())
}

func TestStoreReadCacheSeparatesAuthConfigurations(t *testing.T) {
	backend := newCacheTestStore("audit")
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

func TestStoreReadCacheSkipsErrorsAndEmptyValues(t *testing.T) {
	failing := newCacheTestStore("audit")
	failing.err = errors.New("read failed")
	ac := cacheTestConfig(failing)
	for range 3 {
		_, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
		require.Error(t, err)
	}
	require.Equal(t, 3, failing.total())

	empty := newCacheTestStore("audit")
	empty.empty = true
	ac = cacheTestConfig(empty)
	for range 3 {
		_, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
		require.NoError(t, err)
	}
	require.Equal(t, 3, empty.total())
}

func TestStoreReadCacheSkipsReadsDuringRebind(t *testing.T) {
	backend := newCacheTestStore("audit")
	backend.onGet = func(s *cacheTestStore) {
		if s.total() == 1 {
			s.identity = "logs"
		}
	}
	ac := cacheTestConfig(backend)

	_, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
	require.NoError(t, err)
	backend.identity = "audit"
	_, err = LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
	require.NoError(t, err)

	require.Equal(t, 2, backend.total(), "a value read while the binding changed is not cached")
}

func TestStoreReadCacheSkipsStoresWithoutIdentityName(t *testing.T) {
	backend := &unnamedCacheTestStore{}
	ac := cacheTestConfig(backend)
	for range 3 {
		_, err := LookupStore(ac, nil, StoreOptions{Name: "remote", Stack: "global", Component: "account-map", Key: "full"})
		require.NoError(t, err)
	}
	require.Equal(t, 3, backend.reads)
}

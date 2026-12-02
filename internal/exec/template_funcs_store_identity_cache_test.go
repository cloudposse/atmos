package exec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// identityTemplateStore is an identity-aware store that reports its bound identity, like
// the AWS SSM store. onGet runs inside Get so a test can rebind the store mid-read.
type identityTemplateStore struct {
	identity string
	reads    int
	err      error
	onGet    func(*identityTemplateStore)
}

func (s *identityTemplateStore) Set(_, _, _ string, _ any) error { return nil }
func (s *identityTemplateStore) Get(_, _, _ string) (any, error) {
	s.reads++
	if s.onGet != nil {
		s.onGet(s)
	}
	if s.err != nil {
		return nil, s.err
	}
	return "value-for-" + s.identity, nil
}
func (s *identityTemplateStore) GetKey(_ string) (any, error) { return nil, nil }
func (s *identityTemplateStore) SetAuthContext(_ store.AuthContextResolver, identityName string) {
	s.identity = identityName
}
func (s *identityTemplateStore) ResetAuthContext()    { s.identity = "" }
func (s *identityTemplateStore) IdentityName() string { return s.identity }

// identityTemplateStoreWithoutName is identity-aware but cannot report its binding.
type identityTemplateStoreWithoutName struct{ reads int }

func (s *identityTemplateStoreWithoutName) Set(_, _, _ string, _ any) error { return nil }
func (s *identityTemplateStoreWithoutName) Get(_, _, _ string) (any, error) {
	s.reads++
	return "value", nil
}
func (s *identityTemplateStoreWithoutName) GetKey(_ string) (any, error)                     { return nil, nil }
func (s *identityTemplateStoreWithoutName) SetAuthContext(store.AuthContextResolver, string) {}
func (s *identityTemplateStoreWithoutName) ResetAuthContext()                                {}

func identityTemplateConfig(name string, backend store.Store) *schema.AtmosConfiguration {
	return &schema.AtmosConfiguration{Stores: store.StoreRegistry{name: backend}}
}

func TestStoreTemplateCachesIdentityAwareStorePerIdentity(t *testing.T) {
	backend := &identityTemplateStore{identity: "audit"}
	ac := identityTemplateConfig("identity-cache", backend)

	for range 50 {
		value, err := storeFunc(ac, "identity-cache", "global", "account-map", "full")
		require.NoError(t, err)
		require.Equal(t, "value-for-audit", value)
	}
	require.Equal(t, 1, backend.reads, "repeated reads under one identity hit the cache")

	backend.SetAuthContext(nil, "logs")
	for range 50 {
		value, err := storeFunc(ac, "identity-cache", "global", "account-map", "full")
		require.NoError(t, err)
		require.Equal(t, "value-for-logs", value, "a value cached under another identity is never returned")
	}
	require.Equal(t, 2, backend.reads, "a new identity reads once, then hits its own cache entry")
}

func TestStoreTemplateIdentityAwareStoreErrorsAreNotCached(t *testing.T) {
	backend := &identityTemplateStore{identity: "audit", err: errors.New("read failed")}
	ac := identityTemplateConfig("identity-cache-errors", backend)

	for range 3 {
		_, err := storeFunc(ac, "identity-cache-errors", "global", "account-map", "full")
		require.Error(t, err)
	}
	require.Equal(t, 3, backend.reads)
}

func TestStoreTemplateIdentityAwareStoreRebindDuringReadIsNotCached(t *testing.T) {
	backend := &identityTemplateStore{identity: "audit"}
	backend.onGet = func(s *identityTemplateStore) {
		if s.reads == 1 {
			s.identity = "logs"
		}
	}
	ac := identityTemplateConfig("identity-cache-rebind", backend)

	_, err := storeFunc(ac, "identity-cache-rebind", "global", "account-map", "full")
	require.NoError(t, err)
	backend.identity = "audit"
	_, err = storeFunc(ac, "identity-cache-rebind", "global", "account-map", "full")
	require.NoError(t, err)
	require.Equal(t, 2, backend.reads, "a value read while the binding changed is not cached")
}

func TestStoreTemplateIdentityAwareStoreWithoutIdentityNameIsNotCached(t *testing.T) {
	backend := &identityTemplateStoreWithoutName{}
	ac := identityTemplateConfig("identity-cache-unnamed", backend)

	for range 3 {
		_, err := storeFunc(ac, "identity-cache-unnamed", "global", "account-map", "full")
		require.NoError(t, err)
	}
	require.Equal(t, 3, backend.reads)
}

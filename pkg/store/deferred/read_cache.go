package deferred

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// readCache holds successful store reads, so repeated `!store`, `!store.get` and
// `atmos.Store` reads of one key under one credential binding hit the backend once.
// Multi-component Terraform runs bind every store to an auth resolver, which used to
// bypass every other cache and turned each reference into a live read.
//
// Entries are grouped by readScope. The scope holds the store, resolver and auth manager
// values (not their addresses), which keeps them alive while they have entries, so a new
// object at a reused address never inherits another object's reads.
var readCache sync.Map // readScope -> *sync.Map (readCacheKey -> value)

// readWrites counts store writes. A read is cached only when no write happened while it
// ran, so a value read before a write is never stored after it.
var readWrites atomic.Uint64

// readCacheMu orders invalidation against storing a new entry, so an entry checked
// against the write count cannot be stored after a write has invalidated its store.
var readCacheMu sync.Mutex

func init() {
	store.OnWrite(invalidateReads)
}

// readScope is the credential binding a read was made under.
type readScope struct {
	backend  store.Store
	resolver store.AuthContextResolver
	manager  any
}

// invalidateReads drops every cached read of backend after a write to it.
func invalidateReads(backend store.Store) {
	readCacheMu.Lock()
	defer readCacheMu.Unlock()
	readWrites.Add(1)
	readCache.Range(func(scope, _ any) bool {
		if scope.(readScope).backend == backend {
			readCache.Delete(scope)
		}
		return true
	})
}

// readCacheFields identifies one store read within a scope. Every field that can change
// the value or the credentials used to read it is a separate field, so distinct requests
// never share an entry.
type readCacheFields struct {
	BasePath     string
	ConfigPath   string
	AuthStack    string
	Identity     string
	Auth         *schema.AuthConfig
	AuthDisabled bool
	StoreConfig  store.StoreConfig
	StoreName    string
	Stack        string
	Component    string
	Key          string
	GetKey       bool
}

// readCacheEntry returns the scope and key for a read, or false when the read must not be
// cached. Call it while the store's auth binding is held (inside WithStoreAuth).
func readCacheEntry(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, p *storeParams, getKey bool) (readScope, string, bool) {
	backend := ac.Stores[p.storeName]
	if !isPointer(backend) || !isComparable(ac.AuthManager) {
		return readScope{}, "", false
	}
	identity, resolver, ok := storeBinding(backend)
	if !ok {
		return readScope{}, "", false
	}
	effectiveAuth, ok := effectiveReadAuth(ac, info)
	if !ok {
		return readScope{}, "", false
	}
	encoded, err := json.Marshal(readCacheFields{
		BasePath:     ac.BasePath,
		ConfigPath:   ac.CliConfigPath,
		AuthStack:    readAuthStack(ac, info, p.storeName, effectiveAuth),
		Identity:     identity,
		Auth:         effectiveAuth,
		AuthDisabled: (info != nil && info.AuthDisabled) || authdeferred.AuthDisabled(ac.AuthManager),
		StoreConfig:  ac.StoresConfig[p.storeName],
		StoreName:    p.storeName,
		Stack:        p.stack,
		Component:    p.component,
		Key:          p.key,
		GetKey:       getKey,
	})
	if err != nil {
		return readScope{}, "", false
	}
	scope := readScope{backend: backend, resolver: resolver, manager: ac.AuthManager}
	return scope, fmt.Sprintf("%x", sha256.Sum256(encoded)), true
}

// storeBinding returns the identity and resolver an identity-aware store reads with.
// Identity-aware stores that cannot report their binding are not cached.
func storeBinding(backend store.Store) (string, store.AuthContextResolver, bool) {
	if _, identityAware := backend.(store.IdentityAwareStore); !identityAware {
		return "", nil, true
	}
	bound, ok := backend.(store.BoundIdentityStore)
	if !ok {
		return "", nil, false
	}
	resolver := bound.AuthResolver()
	if !isComparable(resolver) {
		return "", nil, false
	}
	return bound.IdentityName(), resolver, true
}

// effectiveReadAuth returns the auth configuration that applies to the read: the global
// configuration merged with the calling component's `auth` section, as resolved by
// WithStoreAuth. It returns false when the merge fails.
func effectiveReadAuth(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (*schema.AuthConfig, bool) {
	if info == nil {
		return &ac.Auth, true
	}
	componentAuth, _ := info.ComponentSection[cfg.AuthSectionName].(map[string]any)
	if len(componentAuth) == 0 {
		return &ac.Auth, true
	}
	merged, err := auth.MergeStoredComponentAuthFromConfig(&ac.Auth, info.ComponentSection, ac, cfg.AuthSectionName)
	return merged, err == nil
}

// readAuthStack keeps callers in different stacks apart whenever an identity can apply,
// because an identity can select stack-specific endpoints. With ambient credentials,
// callers share entries.
func readAuthStack(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, storeName string, effectiveAuth *schema.AuthConfig) string {
	if info == nil || (ac.StoresConfig[storeName].Identity == "" && len(effectiveAuth.Identities) == 0) {
		return ""
	}
	return info.Stack
}

func isPointer(value any) bool {
	v := reflect.ValueOf(value)
	return value != nil && v.Kind() == reflect.Pointer && !v.IsNil()
}

// isComparable reports whether value can be part of a map key.
func isComparable(value any) bool {
	return value == nil || reflect.TypeOf(value).Comparable()
}

// cachedStoreRead returns a cached value for the read, or performs it and caches a
// successful, non-nil result. A result is not cached when the store's binding changed or
// the store was written to while the read ran.
func cachedStoreRead(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, p *storeParams, getKey bool, read func() (any, error)) (any, error) {
	writes := readWrites.Load()
	scope, key, cacheable := readCacheEntry(ac, info, p, getKey)
	if value, hit := cachedRead(scope, key, cacheable); hit {
		return value, nil
	}

	value, err := read()
	if err != nil || value == nil || !cacheable {
		return value, err
	}
	afterScope, afterKey, stillCacheable := readCacheEntry(ac, info, p, getKey)
	if stillCacheable && afterScope == scope && afterKey == key {
		storeRead(scope, key, value, writes)
	}
	return value, nil
}

func cachedRead(scope readScope, key string, cacheable bool) (any, bool) {
	if !cacheable {
		return nil, false
	}
	entries, found := readCache.Load(scope)
	if !found {
		return nil, false
	}
	value, hit := entries.(*sync.Map).Load(key)
	if !hit {
		return nil, false
	}
	return copyValue(value)
}

// storeRead caches a copy of value unless the store was written to since writes was
// counted. The caller keeps the original, so changing it cannot change the cache.
func storeRead(scope readScope, key string, value any, writes uint64) {
	cached, ok := copyValue(value)
	if !ok {
		return
	}
	readCacheMu.Lock()
	defer readCacheMu.Unlock()
	if readWrites.Load() != writes {
		return
	}
	entries, _ := readCache.LoadOrStore(scope, &sync.Map{})
	entries.(*sync.Map).Store(key, cached)
}

// copyValue returns a deep copy of a store value, so maps and slices handed to one
// caller (and possibly changed by a template) are never shared with another read. It
// returns false when the value cannot be copied; such a value is not cached.
func copyValue(value any) (any, bool) {
	switch value.(type) {
	case map[string]any, []any:
	default:
		if v := reflect.ValueOf(value); v.Kind() != reflect.Map && v.Kind() != reflect.Slice {
			return value, true
		}
	}
	copied, err := merge.DeepCopyMap(map[string]any{"value": value})
	if err != nil {
		return nil, false
	}
	return copied["value"], true
}

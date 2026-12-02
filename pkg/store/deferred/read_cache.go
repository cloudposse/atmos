package deferred

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// readCache maps each store instance to its successful reads, so repeated
// `!store`, `!store.get` and `atmos.Store` reads of one key under one binding hit the
// backend once. Multi-component Terraform runs bind every store to an auth resolver,
// which used to bypass every other cache and turned each reference into a live read.
// Keying by the store value (not its address) keeps the store alive while it has
// entries, so a new store can never inherit another store's cached reads.
var readCache sync.Map // store.Store -> *sync.Map (readCacheKey -> value)

func backendReadCache(backend store.Store) *sync.Map {
	entries, _ := readCache.LoadOrStore(backend, &sync.Map{})
	return entries.(*sync.Map)
}

// readCacheFields identifies one store read. Every field that can change the value or
// the credentials used to read it is a separate field, so distinct requests never share
// an entry.
type readCacheFields struct {
	BasePath     string
	ConfigPath   string
	AuthStack    string
	Identity     string
	AuthManager  string
	Auth         *schema.AuthConfig
	AuthDisabled bool
	StoreConfig  store.StoreConfig
	StoreName    string
	Stack        string
	Component    string
	Key          string
	GetKey       bool
}

// readCacheKey returns the readCache key for a read, or false when the read must not be
// cached: the store is not pointer-backed, an identity-aware store cannot report the
// identity it is bound to, or the effective auth configuration cannot be determined.
// Call it while the store's auth binding is held (inside WithStoreAuth).
func readCacheKey(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, p *storeParams, getKey bool) (string, bool) {
	backend := ac.Stores[p.storeName]
	backendValue := reflect.ValueOf(backend)
	if backend == nil || backendValue.Kind() != reflect.Pointer || backendValue.IsNil() {
		return "", false
	}

	identity := ""
	if _, identityAware := backend.(store.IdentityAwareStore); identityAware {
		named, ok := backend.(interface{ IdentityName() string })
		if !ok {
			return "", false
		}
		identity = named.IdentityName()
	}

	effectiveAuth := &ac.Auth
	if info != nil {
		if componentAuth, _ := info.ComponentSection[cfg.AuthSectionName].(map[string]any); len(componentAuth) > 0 {
			merged, err := auth.MergeComponentAuthFromConfig(&ac.Auth, info.ComponentSection, ac, cfg.AuthSectionName)
			if err != nil {
				return "", false
			}
			effectiveAuth = merged
		}
	}

	// An identity can select stack-specific endpoints, so keep callers in different stacks
	// apart whenever an identity can apply; with ambient credentials they share entries.
	authStack := ""
	if info != nil && (ac.StoresConfig[p.storeName].Identity != "" || len(effectiveAuth.Identities) > 0) {
		authStack = info.Stack
	}

	encoded, err := json.Marshal(readCacheFields{
		BasePath:     ac.BasePath,
		ConfigPath:   ac.CliConfigPath,
		AuthStack:    authStack,
		Identity:     identity,
		AuthManager:  fmt.Sprintf("%p", ac.AuthManager),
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
		return "", false
	}
	return fmt.Sprintf("%x", sha256.Sum256(encoded)), true
}

// cachedStoreRead returns a cached value for the read, or performs it and caches a
// successful, non-nil result. A result is not cached when the store's binding changed
// during the read.
func cachedStoreRead(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, p *storeParams, getKey bool, read func() (any, error)) (any, error) {
	key, cacheable := readCacheKey(ac, info, p, getKey)
	var entries *sync.Map
	if cacheable {
		entries = backendReadCache(ac.Stores[p.storeName])
		if value, found := entries.Load(key); found {
			return value, nil
		}
	}

	value, err := read()
	if err != nil || value == nil || !cacheable {
		return value, err
	}
	if after, stillCacheable := readCacheKey(ac, info, p, getKey); stillCacheable && after == key {
		entries.Store(key, value)
	}
	return value, nil
}

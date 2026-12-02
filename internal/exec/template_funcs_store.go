package exec

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	authdeferred "github.com/cloudposse/atmos/pkg/auth/deferred"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	stackdeferred "github.com/cloudposse/atmos/pkg/stack/deferred"
	"github.com/cloudposse/atmos/pkg/store"
	storedeferred "github.com/cloudposse/atmos/pkg/store/deferred"
)

var storeFuncSyncMap = sync.Map{}

func deferredStoreFunc(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, opts storedeferred.StoreOptions) (any, error) {
	lookup := func() (any, error) { return storedeferred.LookupStore(ac, info, opts) }
	cacheKey, ok := deferredStoreCacheKey(ac, info, opts)
	if !ok {
		return lookup()
	}
	return stackdeferred.StoreValue(ac, cacheKey, lookup)
}

// Only pointer-backed stores are cached. Their address identifies the live
// backend, so separate registries cannot share values within an invocation.
func deferredStoreCacheKey(ac *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo, opts storedeferred.StoreOptions) (string, bool) {
	backend := ac.Stores[opts.Name]
	if backend == nil {
		return "", false
	}
	backendValue := reflect.ValueOf(backend)
	if backendValue.Kind() != reflect.Pointer || backendValue.IsNil() {
		return "", false
	}
	storeConfig := ac.StoresConfig[opts.Name]
	if storeConfig.Secret {
		return "", false
	}
	var stack string
	var section map[string]any
	var disabled bool
	if info != nil {
		stack, section, disabled = info.Stack, info.ComponentSection, info.AuthDisabled
	}
	// Hash the global config directly when there are no component overrides.
	// This is read-only: copying and round-tripping it through mapstructure for
	// every reference is unnecessary, including for the generated empty auth map.
	effectiveAuth := &ac.Auth
	if componentAuth, _ := section[cfg.AuthSectionName].(map[string]any); len(componentAuth) > 0 {
		var err error
		effectiveAuth, err = auth.MergeComponentAuthFromConfig(&ac.Auth, section, ac, cfg.AuthSectionName)
		if err != nil {
			return "", false
		}
	}
	// Without a configured identity, authentication returns no manager and the
	// backend uses ambient credentials. The caller stack cannot change that
	// binding; the requested store stack remains part of opts below. Keep caller
	// isolation whenever an identity can select stack-specific endpoints.
	if storeConfig.Identity == "" && len(effectiveAuth.Identities) == 0 {
		stack = ""
	}
	encoded, err := json.Marshal(struct {
		BasePath, ConfigPath, AuthStack string
		AuthDisabled                    bool
		Auth                            *schema.AuthConfig
		Store                           store.StoreConfig
		Lookup                          storedeferred.StoreOptions
	}{ac.BasePath, ac.CliConfigPath, stack, disabled || authdeferred.AuthDisabled(ac.AuthManager), effectiveAuth, storeConfig, opts})
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%x:%x", backendValue.Pointer(), sha256.Sum256(encoded)), true
}

// identityAwareStoreCacheKey returns the storeFuncSyncMap key for an identity-aware store:
// the store instance (pointer) and the identity it is currently bound to, so a value read
// under one identity is never returned under another. It reports false when the store is
// not pointer-backed or cannot report its bound identity.
func identityAwareStoreCacheKey(backend store.Store, slug string) (string, bool) {
	identified, ok := backend.(interface{ IdentityName() string })
	if !ok {
		return "", false
	}
	backendValue := reflect.ValueOf(backend)
	if backendValue.Kind() != reflect.Pointer || backendValue.IsNil() {
		return "", false
	}
	return fmt.Sprintf("%x|%s|%s", backendValue.Pointer(), identified.IdentityName(), slug), true
}

func storeFunc(
	atmosConfig *schema.AtmosConfiguration,
	storeName string,
	stack string,
	component string,
	key string,
) (any, error) {
	functionName := fmt.Sprintf("atmos.Store(%s, %s, %s, %s)", storeName, stack, component, key)
	slug := fmt.Sprintf("%s-%s-%s-%s", storeName, stack, component, key)

	log.Debug("Executing template function", "function", functionName)

	if cfg, ok := atmosConfig.StoresConfig[storeName]; ok && cfg.Secret {
		return nil, fmt.Errorf("%w: store %q (in %s)", errUtils.ErrStoreIsSecret, storeName, functionName)
	}
	backend := atmosConfig.Stores[storeName]
	if backend == nil {
		return nil, fmt.Errorf("%w: %s\nstore '%s' not found", errUtils.ErrInvalidTemplateFunc, functionName, storeName)
	}
	// Identity-aware stores must resolve within the current binding, never a value cached
	// under another identity. Key their cache entries by the store instance and its bound
	// identity; stores that cannot report their binding are not cached.
	_, identityAware := backend.(store.IdentityAwareStore)
	cacheKey, cacheable := slug, true
	if identityAware {
		cacheKey, cacheable = identityAwareStoreCacheKey(backend, slug)
	}

	// If the result for the component in the stack already exists in the cache, return it
	if cacheable {
		if existing, found := storeFuncSyncMap.Load(cacheKey); found && existing != nil {
			log.Debug("Cache hit for template function", "function", functionName, "result", existing)
			return existing, nil
		}
	}

	// Retrieve the value while authentication binding and the complete read share a lock.
	value, err := storedeferred.LookupStore(atmosConfig, nil, storedeferred.StoreOptions{Name: storeName, Stack: stack, Component: component, Key: key})
	if err != nil {
		if identityAware {
			return nil, err
		}
		value = nil
	}

	// Cache an identity-aware value only if the binding did not change during the read
	// and the read returned a value, so a later call can still retry.
	if identityAware {
		afterKey, stillCacheable := identityAwareStoreCacheKey(backend, slug)
		cacheable = cacheable && stillCacheable && afterKey == cacheKey && value != nil
	}
	if cacheable {
		storeFuncSyncMap.Store(cacheKey, value)
	}

	log.Debug("Executed template function", "function", functionName, "result", value)

	return value, nil
}

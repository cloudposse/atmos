package providers

import (
	"fmt"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
)

// init self-registers the store-backed track (track 1) so backend selection is a
// registry lookup rather than a central switch. The store track ignores the
// stack/component `secrets.providers` map.
func init() {
	Register(TrackStore, func(atmosConfig *schema.AtmosConfiguration, name string, _ map[string]any) (Provider, error) {
		return newStoreProvider(atmosConfig, name)
	})
}

// storeProvider adapts a `secret: true` store (track 1) to the Provider interface.
type storeProvider struct {
	name  string
	store store.Store
	kind  string
}

// newStoreProvider builds a store-backed provider, validating that the named store exists and
// is marked `secret: true`.
func newStoreProvider(atmosConfig *schema.AtmosConfiguration, name string) (Provider, error) {
	defer perf.Track(atmosConfig, "providers.newStoreProvider")()

	cfg, ok := atmosConfig.StoresConfig[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrStoreNotFound, name)
	}
	if !cfg.Secret {
		return nil, fmt.Errorf("%w: %q", ErrStoreNotSecret, name)
	}
	s, ok := atmosConfig.Stores[name]
	if !ok || s == nil {
		return nil, fmt.Errorf("%w: %q (registry)", ErrStoreNotFound, name)
	}

	kind := cfg.Kind
	if kind == "" {
		kind = cfg.Type
	}

	return &storeProvider{name: name, store: s, kind: kind}, nil
}

func (p *storeProvider) Kind() string {
	defer perf.Track(nil, "providers.storeProvider.Kind")()

	return p.kind
}

// SupportsScope reports the scopes a KV store can represent. Stores compose the key path, so all
// scopes work: instance scope includes the stack and component segments, stack scope omits the
// component, and global scope omits both (one key per backend, shared everywhere).
func (p *storeProvider) SupportsScope(scope Scope) bool {
	defer perf.Track(nil, "providers.storeProvider.SupportsScope")()

	return scope == "" || scope == ScopeStack || scope == ScopeInstance || scope == ScopeGlobal
}

func (p *storeProvider) Set(coord Coordinate, value any) error {
	defer perf.Track(nil, "providers.storeProvider.Set")()

	return p.store.Set(coord.Stack, coord.Component, coord.Key, value)
}

func (p *storeProvider) Get(coord Coordinate) (any, error) {
	defer perf.Track(nil, "providers.storeProvider.Get")()

	return p.store.Get(coord.Stack, coord.Component, coord.Key)
}

// Prefetch forwards to the store's batch capability (store.BatchResolver). For a store that
// resolves one value at a time it does nothing.
func (p *storeProvider) Prefetch(coords []Coordinate) error {
	defer perf.Track(nil, "providers.storeProvider.Prefetch")()

	batch, ok := p.store.(store.BatchResolver)
	if !ok || len(coords) == 0 {
		return nil
	}
	return batch.Prefetch(keyRefs(coords))
}

// PrefetchStatus forwards to the store's batch existence capability (store.BatchStatusStore).
// For a store without it, it does nothing.
func (p *storeProvider) PrefetchStatus(coords []Coordinate) error {
	defer perf.Track(nil, "providers.storeProvider.PrefetchStatus")()

	batch, ok := p.store.(store.BatchStatusStore)
	if !ok || len(coords) == 0 {
		return nil
	}
	return batch.PrefetchStatus(keyRefs(coords))
}

// keyRefs converts coordinates to the store's addressing.
func keyRefs(coords []Coordinate) []store.KeyRef {
	refs := make([]store.KeyRef, len(coords))
	for i, coord := range coords {
		refs[i] = store.KeyRef{Stack: coord.Stack, Component: coord.Component, Key: coord.Key}
	}
	return refs
}

func (p *storeProvider) GetRaw(coord Coordinate) (string, error) {
	defer perf.Track(nil, "providers.storeProvider.GetRaw")()

	if rawStore, ok := p.store.(store.RawStore); ok {
		return rawStore.GetRaw(coord.Stack, coord.Component, coord.Key)
	}
	value, err := p.store.Get(coord.Stack, coord.Component, coord.Key)
	if err != nil {
		return "", err
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%w: store %q (%s)", ErrRawNotSupported, p.name, p.kind)
	}
	return text, nil
}

func (p *storeProvider) Delete(coord Coordinate) error {
	defer perf.Track(nil, "providers.storeProvider.Delete")()

	ds, ok := p.store.(store.DeletableStore)
	if !ok {
		return fmt.Errorf("%w: store %q (%s)", ErrDeleteNotSupported, p.name, p.kind)
	}
	return ds.Delete(coord.Stack, coord.Component, coord.Key)
}

// LocalStatusCheck reports whether this store's existence check is credential-free. It forwards
// the underlying store's locality (store.LocalStore) — true only for stores that need no network
// or auth (e.g. the OS keychain); remote stores (SSM, Secrets Manager, Key Vault, GCP, Vault,
// 1Password) report false and are checked by `atmos secret list` only under `--verify`.
// Implements the LocalStatus capability.
func (p *storeProvider) LocalStatusCheck() bool {
	defer perf.Track(nil, "providers.storeProvider.LocalStatusCheck")()

	ls, ok := p.store.(store.LocalStore)
	return ok && ls.IsLocal()
}

func (p *storeProvider) Status(coord Coordinate) (bool, error) {
	defer perf.Track(nil, "providers.storeProvider.Status")()

	if ss, ok := p.store.(store.StatusStore); ok {
		return ss.Has(coord.Stack, coord.Component, coord.Key)
	}
	// Fallback: a successful Get implies existence. Note this retrieves (and thus may
	// register) the value; callers that must avoid retrieval should prefer StatusStore.
	// A Get error is treated as "not initialized" for status purposes.
	if _, err := p.store.Get(coord.Stack, coord.Component, coord.Key); err != nil {
		return false, nil
	}
	return true, nil
}

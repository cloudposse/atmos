package store

import (
	"context"
	"reflect"
	"sync"
)

// Rebind applies the SetAuthContext rules shared by identity-aware stores. It returns the
// identity the store reads with afterwards (identityName, or the current identity when
// identityName is empty) and whether the store must drop its client: when the identity
// changes, or when an identity-bound store gets a different resolver. A client
// initialized through the previous resolver must not serve reads under the new one, or a
// read could use the old credentials and be cached under the new binding.
func Rebind(currentIdentity string, currentResolver AuthContextResolver, identityName string, resolver AuthContextResolver) (string, bool) {
	identity := currentIdentity
	if identityName != "" {
		identity = identityName
	}
	if identity != currentIdentity {
		return identity, true
	}
	return identity, identity != "" && !sameResolver(currentResolver, resolver)
}

// sameResolver reports whether a and b are the same resolver. Resolvers whose values
// cannot be compared are treated as different, which only costs a new client. The check
// is on the values, not the types: a comparable struct type that holds an uncomparable
// value (an interface field set to a slice) passes a type check, but == on it panics.
func sameResolver(a, b AuthContextResolver) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if !reflect.ValueOf(a).Comparable() || !reflect.ValueOf(b).Comparable() {
		return false
	}
	return a == b
}

// BoundIdentityStore is an identity-aware store that reports its current credential
// binding. Callers that cache reads use it to keep reads made under different
// credentials apart.
type BoundIdentityStore interface {
	IdentityAwareStore
	// IdentityName returns the identity the store reads with.
	IdentityName() string
	// AuthResolver returns the resolver the store obtains that identity's credentials from.
	AuthResolver() AuthContextResolver
}

var writeObservers struct {
	sync.RWMutex
	fns []func(Store)
}

// OnWrite registers fn to run after every write to a store backend reported by NotifyWrite.
func OnWrite(fn func(Store)) {
	writeObservers.Lock()
	defer writeObservers.Unlock()
	writeObservers.fns = append(writeObservers.fns, fn)
}

// NotifyWrite reports a write (Set or Delete) to backend, so cached reads of that backend
// are dropped. Call it after every write attempt, successful or not: a failed write may
// still have changed the stored value.
func NotifyWrite(backend Store) {
	writeObservers.RLock()
	defer writeObservers.RUnlock()
	for _, fn := range writeObservers.fns {
		fn(backend)
	}
}

// OnePasswordAuthContextResolver resolves an authorized account without exporting any secrets.
type OnePasswordAuthContextResolver interface {
	ResolveOnePasswordAccount(context.Context, string) (string, error)
}

// ExplicitIdentityStore only consumes a configured store identity. Its backend
// chooses whether to authenticate after inspecting its own credential sources.
type ExplicitIdentityStore interface {
	IdentityAwareStore
	UsesExplicitIdentity() bool
}

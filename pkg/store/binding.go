package store

import "sync"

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

package workflow

import (
	"context"
	"reflect"
	"sync"

	authTypes "github.com/cloudposse/atmos/pkg/auth/types"
)

// credentialSlots lets one step at a time prepare identity credentials on each auth manager; see
// PrepareStepEnvironment. Steps on different pointer managers (separate workflow runs, say) never
// wait on each other; managers that are not pointers share one fallback slot.
var credentialSlots = &managerSlots{slots: make(map[any]*managerSlot)}

// managerSlots holds one slot per auth manager while steps use or wait for it.
type managerSlots struct {
	mu    sync.Mutex
	slots map[any]*managerSlot
}

// managerSlot is a one-slot channel rather than a mutex so a step waiting for it can stop when its
// context ends. Users counts the steps holding or waiting for it, so an idle slot is removed.
type managerSlot struct {
	ch    chan struct{}
	users int
}

// sharedSlotKey is the slot for managers that are not pointers.
type sharedSlotKey struct{}

// acquire waits until manager's slot is free or ctx ends. On success the caller must call the
// returned release.
func (s *managerSlots) acquire(ctx context.Context, manager authTypes.AuthManager) (func(), error) {
	key := slotKey(manager)
	s.mu.Lock()
	slot := s.slots[key]
	if slot == nil {
		slot = &managerSlot{ch: make(chan struct{}, 1)}
		s.slots[key] = slot
	}
	slot.users++
	s.mu.Unlock()

	leave := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		slot.users--
		if slot.users == 0 {
			delete(s.slots, key)
		}
	}
	select {
	case slot.ch <- struct{}{}:
		return func() {
			<-slot.ch
			leave()
		}, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

// inUse reports how many managers have a step holding or waiting for their slot.
func (s *managerSlots) inUse() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.slots)
}

// slotKey returns the map key for manager: the manager itself when it is a pointer (auth managers
// are), which is always a valid map key, otherwise one shared key. A comparable struct can still
// panic as a key when it holds an unhashable interface value, so only pointers get their own slot.
func slotKey(manager authTypes.AuthManager) any {
	if manager != nil && reflect.TypeOf(manager).Kind() == reflect.Pointer {
		return manager
	}
	return sharedSlotKey{}
}

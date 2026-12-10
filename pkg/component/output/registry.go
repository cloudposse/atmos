package output

import (
	"fmt"
	"sort"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
)

// Registry maps a component type to its output reader.
type Registry struct {
	mu      sync.RWMutex
	readers map[string]Reader
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{readers: make(map[string]Reader)}
}

// Register adds a reader for a component type. A later registration for the same type replaces the
// earlier one, as the component registry does.
func (r *Registry) Register(componentType string, reader Reader) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.readers[componentType] = reader
}

// ReaderFor returns the reader of a component type, or ErrOutputReaderNotFound.
func (r *Registry) ReaderFor(componentType string) (Reader, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	reader, ok := r.readers[componentType]
	if !ok {
		return nil, fmt.Errorf("%w: %q; registered types: %v", errUtils.ErrOutputReaderNotFound, componentType, r.typesLocked())
	}
	return reader, nil
}

// Types returns the registered component types in sorted order.
func (r *Registry) Types() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.typesLocked()
}

func (r *Registry) typesLocked() []string {
	types := make([]string, 0, len(r.readers))
	for t := range r.readers {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

// defaultRegistry holds the readers that component type packages register in init().
var defaultRegistry = NewRegistry()

// Register adds a reader to the default registry. Component type packages call it from init().
func Register(componentType string, reader Reader) {
	defaultRegistry.Register(componentType, reader)
}

// Default returns the default registry.
func Default() *Registry {
	return defaultRegistry
}

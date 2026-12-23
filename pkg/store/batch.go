package store

// KeyRef addresses one value in a store by stack, component and key, the same arguments Get takes.
type KeyRef struct {
	Stack     string
	Component string
	Key       string
}

// BatchResolver is an optional capability for stores that can fetch many values in one backend
// request. Prefetch loads the values into the store's cache, so the following Get calls for the
// same refs make no further requests. It never returns values: Get stays the only read path, so
// masking and error reporting do not change.
//
// Prefetch is best effort. A ref that fails is left for Get to report with its usual error.
// Stores that resolve one value at a time do not implement it.
type BatchResolver interface {
	Store
	Prefetch(refs []KeyRef) error
}

# Contract: `OutputReader` (Go interface, `pkg/component/output`)

```go
// OutputReader reads the outputs of one component type from the real system.
type OutputReader interface {
	// Contract returns the static keys of the type.
	Contract() OutputContract

	// Read returns the outputs of one component in one stack.
	// It uses the identity of the source component and stops at ctx deadline.
	Read(ctx context.Context, ref ComponentRef) (OutputSet, error)
}

// Register adds a reader for a component type. Called from init().
func Register(componentType string, r OutputReader)
```

Rules: A reader MUST NOT write any file or record (FR-007). It MUST return the sentinel `ErrOutputNotFound` when the component has no output, and `ErrOutputKeyNotFound` for an unknown key. It MUST honor the context deadline. Each type has a mock from `mockgen` (`//go:generate`).

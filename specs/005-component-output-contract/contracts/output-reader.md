# Contract: `Reader` (Go interface, `pkg/component/output`)

```go
// Reader reads the outputs of one component type from the real system.
type Reader interface {
	// Contract returns the static keys of the type.
	Contract() OutputContract

	// Read returns the outputs of one component in one stack.
	// It uses the identity of the source component and stops at ctx deadline.
	Read(ctx context.Context, ref ComponentRef) (Set, error)
}

// Register adds a reader for a component type. Called from init().
func Register(componentType string, r Reader)
```

Rules: A reader MUST NOT write any file or record (FR-007). It MUST return the sentinel `ErrOutputNotFound` when the component has no output, and `ErrOutputKeyNotFound` for an unknown key. It MUST honor the context deadline. Each type has a mock from `mockgen` (`//go:generate`).

## `ArtifactVerifier` (Go interface, `pkg/component/packer`)

```go
// ArtifactVerifier confirms in the real system that a built artifact exists.
type ArtifactVerifier interface {
	// Verify returns the artifact metadata, or an error that names the component, the artifact ID and the builder.
	Verify(ctx context.Context, artifact Artifact, auth Authenticator) (Metadata, error)
}

// RegisterVerifier adds a verifier for a builder type, for example "amazon-ebs" or "hcp-packer".
func RegisterVerifier(builder string, v ArtifactVerifier)
```

Rules: v1 registers AWS (`amazon-*`) and HCP Packer. A builder with no verifier fails the read and names the builder (FR-007e). The `Authenticator` is built from the source component's identity (FR-007d).


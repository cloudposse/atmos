package dtos

// State is the reconciliation state of a component after an operation.
// The CLI classifies it. Atmos Pro also receives the raw exit code.
type State string

const (
	// StateInSync means the component matches its declared configuration.
	StateInSync State = "in_sync"
	// StateOutOfSync means the component differs from its declared configuration.
	StateOutOfSync State = "out_of_sync"
	// StateFailed means the operation could not finish, or the CLI could not learn the state.
	StateFailed State = "failed"
)

// Operation is one of the three operations that Atmos Pro runs on a component.
type Operation string

const (
	// OperationPlan computes the difference between the declared and the real state.
	OperationPlan Operation = "plan"
	// OperationApply makes the real state match the declared state.
	OperationApply Operation = "apply"
	// OperationDestroy removes what the component created.
	OperationDestroy Operation = "destroy"
)

// ComponentExecEntry holds the fields that every component type shares in its
// execution-record extension. One entry describes one component in one run.
// Type-specific details (for example Terraform resource counts) stay in the
// map that ApplyTo writes into.
type ComponentExecEntry struct {
	Component string    `json:"component,omitempty"`
	Stack     string    `json:"stack,omitempty"`
	Operation Operation `json:"operation,omitempty"`
	// ExitCode is the raw exit code of the tool. It is always present.
	ExitCode int `json:"exit_code"`
	// State is the CLI classification. It is empty for commands that do not reconcile.
	State State `json:"state,omitempty"`
	// Emulated is true when the CLI emulated the operation because the tool has no such command.
	Emulated bool `json:"emulated,omitempty"`
	// Deleted is true when `describe affected` marks the component instance as deleted.
	Deleted      bool   `json:"deleted,omitempty"`
	DeletionType string `json:"deletion_type,omitempty"`
}

// ApplyTo writes the entry fields into m, the map form that the extension
// builders use. Optional fields are written only when set. The exit code is
// always written. Keys that the entry does not own stay unchanged.
func (e *ComponentExecEntry) ApplyTo(m map[string]any) {
	if e.Component != "" {
		m["component"] = e.Component
	}
	if e.Stack != "" {
		m["stack"] = e.Stack
	}
	if e.Operation != "" {
		m["operation"] = string(e.Operation)
	}
	m["exit_code"] = e.ExitCode
	if e.State != "" {
		m["state"] = string(e.State)
	}
	if e.Emulated {
		m["emulated"] = true
	}
	if e.Deleted {
		m["deleted"] = true
	}
	if e.DeletionType != "" {
		m["deletion_type"] = e.DeletionType
	}
}

package proexec

import (
	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

// EntryInput is everything NewEntry needs to build one classified entry.
type EntryInput struct {
	Component string
	Stack     string
	Operation dtos.Operation
	Result    component.Result
	// Mapping is the exit-code mapping of the operation. A built-in type supplies it.
	// A custom type supplies the mapping that the user configured.
	Mapping      component.ExitCodeMapping
	Emulated     bool
	Deleted      bool
	DeletionType string
}

// NewEntry builds the classified entry for one component run.
// The state comes from the mapping. An error that has no exit code is failed.
// After a successful destroy, the state is out_of_sync because the source still
// declares the component. It is in_sync when `describe affected` marks the
// instance as deleted, because nothing is left to reconcile.
func NewEntry(in *EntryInput) dtos.ComponentExecEntry {
	defer perf.Track(nil, "proexec.NewEntry")()

	entry := dtos.ComponentExecEntry{
		Component:    in.Component,
		Stack:        in.Stack,
		Operation:    in.Operation,
		ExitCode:     in.Result.ExitCode,
		State:        classify(in),
		Emulated:     in.Emulated,
		Deleted:      in.Deleted,
		DeletionType: in.DeletionType,
	}

	return entry
}

// classify applies the mapping and the destroy rule.
func classify(in *EntryInput) dtos.State {
	if in.Result.Err != nil && in.Result.ExitCode == 0 {
		return dtos.StateFailed
	}

	state := in.Mapping.Classify(in.Result.ExitCode)
	if in.Operation == dtos.OperationDestroy && in.Deleted && state == dtos.StateOutOfSync {
		return dtos.StateInSync
	}

	return state
}

package proexec

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

var (
	testPlanMapping = component.ExitCodeMapping{
		Codes:   map[int]dtos.State{0: dtos.StateInSync, 2: dtos.StateOutOfSync},
		Default: dtos.StateFailed,
	}
	testApplyMapping = component.ExitCodeMapping{
		Codes:   map[int]dtos.State{0: dtos.StateInSync},
		Default: dtos.StateFailed,
	}
	testDestroyMapping = component.ExitCodeMapping{
		Codes:   map[int]dtos.State{0: dtos.StateOutOfSync},
		Default: dtos.StateFailed,
	}
)

func TestNewEntry_State(t *testing.T) {
	tests := []struct {
		name  string
		in    EntryInput
		state dtos.State
	}{
		{name: "plan with no changes", in: EntryInput{Operation: dtos.OperationPlan, Mapping: testPlanMapping}, state: dtos.StateInSync},
		{name: "plan with changes", in: EntryInput{Operation: dtos.OperationPlan, Result: component.Result{ExitCode: 2}, Mapping: testPlanMapping}, state: dtos.StateOutOfSync},
		{name: "plan error", in: EntryInput{Operation: dtos.OperationPlan, Result: component.Result{ExitCode: 1}, Mapping: testPlanMapping}, state: dtos.StateFailed},
		{name: "apply success", in: EntryInput{Operation: dtos.OperationApply, Mapping: testApplyMapping}, state: dtos.StateInSync},
		{name: "apply failure", in: EntryInput{Operation: dtos.OperationApply, Result: component.Result{ExitCode: 1}, Mapping: testApplyMapping}, state: dtos.StateFailed},
		{name: "error without an exit code is failed", in: EntryInput{Operation: dtos.OperationApply, Result: component.Result{Err: errors.New("lookup failed")}, Mapping: testApplyMapping}, state: dtos.StateFailed},
		{name: "destroy of a declared component leaves it out of sync", in: EntryInput{Operation: dtos.OperationDestroy, Mapping: testDestroyMapping}, state: dtos.StateOutOfSync},
		{name: "destroy of a deleted instance is in sync", in: EntryInput{Operation: dtos.OperationDestroy, Mapping: testDestroyMapping, Deleted: true, DeletionType: "component"}, state: dtos.StateInSync},
		{name: "failed destroy of a deleted instance stays failed", in: EntryInput{Operation: dtos.OperationDestroy, Result: component.Result{ExitCode: 1}, Mapping: testDestroyMapping, Deleted: true}, state: dtos.StateFailed},
		{name: "deleted flag does not change a plan", in: EntryInput{Operation: dtos.OperationPlan, Result: component.Result{ExitCode: 2}, Mapping: testPlanMapping, Deleted: true}, state: dtos.StateOutOfSync},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.state, NewEntry(&tt.in).State)
		})
	}
}

func TestNewEntry_CopiesIdentityAndFlags(t *testing.T) {
	got := NewEntry(&EntryInput{
		Component:    "vpc",
		Stack:        "plat-use2-dev",
		Operation:    dtos.OperationDestroy,
		Result:       component.Result{ExitCode: 0},
		Mapping:      testDestroyMapping,
		Emulated:     true,
		Deleted:      true,
		DeletionType: "stack",
	})

	assert.Equal(t, dtos.ComponentExecEntry{
		Component:    "vpc",
		Stack:        "plat-use2-dev",
		Operation:    dtos.OperationDestroy,
		ExitCode:     0,
		State:        dtos.StateInSync,
		Emulated:     true,
		Deleted:      true,
		DeletionType: "stack",
	}, got)
}

func TestNewEntry_KeepsRawExitCode(t *testing.T) {
	got := NewEntry(&EntryInput{Operation: dtos.OperationPlan, Result: component.Result{ExitCode: 2}, Mapping: testPlanMapping})
	assert.Equal(t, 2, got.ExitCode)
}

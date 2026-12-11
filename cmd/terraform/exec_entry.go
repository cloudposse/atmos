package terraform

import (
	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/proexec"
)

// terraformOperation maps a Terraform subcommand to the operation that Atmos Pro runs.
// `deploy` is an apply. A subcommand that is not an operation, such as `output`, returns false.
func terraformOperation(subCommand string) (dtos.Operation, bool) {
	switch subCommand {
	case terraformSubCommandPlan:
		return dtos.OperationPlan, true
	case terraformSubCommandApply, "deploy":
		return dtos.OperationApply, true
	case "destroy":
		return dtos.OperationDestroy, true
	default:
		return "", false
	}
}

// terraformMapping is the built-in exit-code mapping of a Terraform operation.
//
// A plan uses -detailed-exitcode: 0 means no changes, 2 means changes and 1 means an error.
// An apply is in sync only when it succeeds. A successful destroy leaves the component
// out of sync with its declared configuration, unless the instance is deleted. NewEntry
// applies that exception.
func terraformMapping(op dtos.Operation) component.ExitCodeMapping {
	switch op {
	case dtos.OperationPlan:
		return component.ExitCodeMapping{
			Codes:   map[int]dtos.State{0: dtos.StateInSync, 2: dtos.StateOutOfSync},
			Default: dtos.StateFailed,
		}
	case dtos.OperationDestroy:
		return component.ExitCodeMapping{
			Codes:   map[int]dtos.State{0: dtos.StateOutOfSync},
			Default: dtos.StateFailed,
		}
	default:
		return component.ExitCodeMapping{
			Codes:   map[int]dtos.State{0: dtos.StateInSync},
			Default: dtos.StateFailed,
		}
	}
}

// applyTerraformEntry adds the shared entry fields to a Terraform execution entry:
// the operation, the raw exit code and the classified state.
// A subcommand that is not an operation leaves the entry unchanged.
func applyTerraformEntry(execData map[string]any, subCommand string, exitCode int) {
	op, ok := terraformOperation(subCommand)
	if !ok {
		return
	}

	entry := proexec.NewEntry(&proexec.EntryInput{
		Operation: op,
		Result:    component.Result{ExitCode: exitCode},
		Mapping:   terraformMapping(op),
	})
	entry.ApplyTo(execData)
}

package component

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

func TestExitCodeMapping_Classify(t *testing.T) {
	terraformPlan := ExitCodeMapping{
		Codes:   map[int]dtos.State{0: dtos.StateInSync, 2: dtos.StateOutOfSync},
		Default: dtos.StateFailed,
	}

	tests := []struct {
		name    string
		mapping ExitCodeMapping
		code    int
		want    dtos.State
	}{
		{name: "mapped zero", mapping: terraformPlan, code: 0, want: dtos.StateInSync},
		{name: "mapped two", mapping: terraformPlan, code: 2, want: dtos.StateOutOfSync},
		{name: "unmapped code uses the default", mapping: terraformPlan, code: 1, want: dtos.StateFailed},
		{name: "custom default", mapping: ExitCodeMapping{Codes: map[int]dtos.State{0: dtos.StateInSync}, Default: dtos.StateOutOfSync}, code: 7, want: dtos.StateOutOfSync},
		{name: "no default means failed", mapping: ExitCodeMapping{Codes: map[int]dtos.State{0: dtos.StateInSync}}, code: 3, want: dtos.StateFailed},
		{name: "empty mapping means failed", mapping: ExitCodeMapping{}, code: 0, want: dtos.StateFailed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.mapping.Classify(tt.code))
		})
	}
}

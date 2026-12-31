package dtos

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComponentExecEntry_JSON(t *testing.T) {
	tests := []struct {
		name  string
		entry ComponentExecEntry
		want  string
	}{
		{
			name:  "plan with changes",
			entry: ComponentExecEntry{Component: "vpc", Stack: "plat-use2-dev", Operation: OperationPlan, ExitCode: 2, State: StateOutOfSync},
			want:  `{"component":"vpc","stack":"plat-use2-dev","operation":"plan","exit_code":2,"state":"out_of_sync"}`,
		},
		{
			name:  "exit code zero is always present",
			entry: ComponentExecEntry{Operation: OperationApply, ExitCode: 0, State: StateInSync},
			want:  `{"operation":"apply","exit_code":0,"state":"in_sync"}`,
		},
		{
			name:  "emulated deleted destroy",
			entry: ComponentExecEntry{Operation: OperationDestroy, State: StateInSync, Emulated: true, Deleted: true, DeletionType: "component"},
			want:  `{"operation":"destroy","exit_code":0,"state":"in_sync","emulated":true,"deleted":true,"deletion_type":"component"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.entry)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

func TestComponentExecEntry_ApplyTo(t *testing.T) {
	t.Run("sets classification keys and keeps unrelated keys", func(t *testing.T) {
		m := map[string]any{"logs": "abc", "exit_code": 99}
		entry := ComponentExecEntry{Operation: OperationPlan, ExitCode: 2, State: StateOutOfSync}
		entry.ApplyTo(m)

		assert.Equal(t, "abc", m["logs"])
		assert.Equal(t, 2, m["exit_code"], "the entry exit code replaces the earlier value")
		assert.Equal(t, "plan", m["operation"])
		assert.Equal(t, "out_of_sync", m["state"])
		for _, key := range []string{"emulated", "deleted", "deletion_type"} {
			assert.NotContains(t, m, key, "optional key %q must be absent when unset", key)
		}
	})

	t.Run("sets optional keys when present", func(t *testing.T) {
		m := map[string]any{}
		entry := ComponentExecEntry{Operation: OperationDestroy, State: StateInSync, Emulated: true, Deleted: true, DeletionType: "stack"}
		entry.ApplyTo(m)

		assert.Equal(t, true, m["emulated"])
		assert.Equal(t, true, m["deleted"])
		assert.Equal(t, "stack", m["deletion_type"])
	})

	t.Run("an entry with no state omits the state key", func(t *testing.T) {
		m := map[string]any{}
		entry := ComponentExecEntry{ExitCode: 1}
		entry.ApplyTo(m)

		assert.NotContains(t, m, "state")
		assert.NotContains(t, m, "operation")
		assert.Equal(t, 1, m["exit_code"])
	})
}

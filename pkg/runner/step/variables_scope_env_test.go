package step

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVariablesScopeProcessEnv(t *testing.T) {
	tests := []struct {
		name     string
		scoped   []string
		expected map[string]string
	}{
		{
			name:     "replaces the environment and drops keys that are not in the new one",
			scoped:   []string{"DOCKER_CONFIG=/tmp/docker", "AWS_PROFILE=dev"},
			expected: map[string]string{"DOCKER_CONFIG": "/tmp/docker", "AWS_PROFILE": "dev"},
		},
		{
			name:     "later duplicate entries win",
			scoped:   []string{"A=first", "B=keep", "A=second"},
			expected: map[string]string{"A": "second", "B": "keep"},
		},
		{
			name:     "malformed entries are ignored",
			scoped:   []string{"NOEQUALS", "=novalue-key", "OK=1", "EMPTY="},
			expected: map[string]string{"OK": "1", "EMPTY": ""},
		},
		{
			name:     "values keep embedded equals signs",
			scoped:   []string{"URL=http://x?a=b"},
			expected: map[string]string{"URL": "http://x?a=b"},
		},
		{
			name:     "an empty environment clears the process env",
			scoped:   nil,
			expected: map[string]string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vars := NewVariables()
			vars.Env = map[string]string{"ORIGINAL": "yes", "A": "orig"}
			original := map[string]string{"ORIGINAL": "yes", "A": "orig"}

			restore := vars.ScopeProcessEnv(tt.scoped)
			assert.Equal(t, tt.expected, vars.Env, "scoped env is in effect")
			_, hasOriginal := vars.Env["ORIGINAL"]
			assert.False(t, hasOriginal, "keys outside the scoped env are dropped")

			restore()
			assert.Equal(t, original, vars.Env, "restore returns the original contents")
		})
	}
}

func TestVariablesScopeProcessEnvDoesNotMutateOriginal(t *testing.T) {
	vars := NewVariables()
	vars.Env = map[string]string{"ORIGINAL": "yes"}
	before := vars.Env

	restore := vars.ScopeProcessEnv([]string{"SCOPED=1"})
	// Mutating the scoped map must not leak into the original map (scoped -> original isolation).
	vars.Env["LEAK"] = "x"
	restore()

	assert.Equal(t, map[string]string{"ORIGINAL": "yes"}, before)
	assert.Equal(t, map[string]string{"ORIGINAL": "yes"}, vars.Env)
}

func TestVariablesScopeProcessEnvLeavesTemplateEnvAlone(t *testing.T) {
	vars := NewVariables()
	vars.SetEnv("TPL_VAR", "from-template")

	restore := vars.ScopeProcessEnv([]string{"SECRET=hunter2"})
	defer restore()

	got, err := vars.Resolve("{{ .env.TPL_VAR }}")
	require.NoError(t, err)
	assert.Equal(t, "from-template", got, "template env still sees the original variable")

	got, err = vars.Resolve(`{{ index .env "SECRET" }}`)
	require.NoError(t, err)
	assert.NotContains(t, got, "hunter2", "scoped credentials are never readable from templates")
}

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
	// A key set during the scope is carried into the restored environment, but never written
	// into the map that was in effect before the scope (scoped -> original isolation).
	vars.Env["EXPORTED"] = "x"
	restore()

	assert.Equal(t, map[string]string{"ORIGINAL": "yes"}, before, "the previous map is not mutated")
	assert.Equal(t, map[string]string{"ORIGINAL": "yes", "EXPORTED": "x"}, vars.Env)

	// The restored map is independent of the previous one (original -> restored isolation).
	before["LATE"] = "y"
	assert.NotContains(t, vars.Env, "LATE")
}

func TestVariablesScopeProcessEnvRestoreCarriesStepExports(t *testing.T) {
	tests := []struct {
		name     string
		previous map[string]string
		scoped   []string
		step     func(v *Variables)
		expected map[string]string
	}{
		{
			name:     "an export made during the scope survives the restore",
			previous: map[string]string{"KEEP": "1"},
			scoped:   []string{"KEEP=1", "AWS_ACCESS_KEY_ID=secret"},
			step:     func(v *Variables) { v.SetProcessEnv("EXPORTED", "from-step") },
			expected: map[string]string{"KEEP": "1", "EXPORTED": "from-step"},
		},
		{
			name:     "identity-only keys are gone after the restore",
			previous: map[string]string{"KEEP": "1"},
			scoped:   []string{"KEEP=1", "AWS_ACCESS_KEY_ID=secret", "DOCKER_CONFIG=/identity"},
			step:     func(*Variables) {},
			expected: map[string]string{"KEEP": "1"},
		},
		{
			name:     "a key the identity overrode and the step left alone returns to its original value",
			previous: map[string]string{"DOCKER_CONFIG": "/original"},
			scoped:   []string{"DOCKER_CONFIG=/identity"},
			step:     func(*Variables) {},
			expected: map[string]string{"DOCKER_CONFIG": "/original"},
		},
		{
			name:     "a key the step overrides during the scope keeps the step's value",
			previous: map[string]string{"DOCKER_CONFIG": "/original"},
			scoped:   []string{"DOCKER_CONFIG=/identity"},
			step:     func(v *Variables) { v.SetProcessEnv("DOCKER_CONFIG", "/from-step") },
			expected: map[string]string{"DOCKER_CONFIG": "/from-step"},
		},
		{
			name:     "a key the step overrides keeps its value when the identity did not provide it",
			previous: map[string]string{"A": "1"},
			scoped:   []string{"CRED=secret"},
			step:     func(v *Variables) { v.SetProcessEnv("A", "2") },
			expected: map[string]string{"A": "2"},
		},
		{
			name:     "keys the identity environment omitted are restored",
			previous: map[string]string{"A": "1", "B": "2"},
			scoped:   []string{"CRED=secret"},
			step:     func(*Variables) {},
			expected: map[string]string{"A": "1", "B": "2"},
		},
		{
			name:     "a no-op scope restores the previous environment exactly",
			previous: map[string]string{"A": "1"},
			scoped:   []string{"A=1"},
			step:     func(*Variables) {},
			expected: map[string]string{"A": "1"},
		},
		{
			name:     "a nil previous environment with nothing exported stays nil",
			previous: nil,
			scoped:   []string{"CRED=secret"},
			step:     func(*Variables) {},
			expected: nil,
		},
		{
			name:     "a nil previous environment still receives an export",
			previous: nil,
			scoped:   []string{"CRED=secret"},
			step:     func(v *Variables) { v.SetProcessEnv("EXPORTED", "x") },
			expected: map[string]string{"EXPORTED": "x"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vars := NewVariables()
			vars.Env = tt.previous

			restore := vars.ScopeProcessEnv(tt.scoped)
			tt.step(vars)
			restore()

			assert.Equal(t, tt.expected, vars.Env)
		})
	}
}

func TestVariablesScopeProcessEnvNestedScopes(t *testing.T) {
	vars := NewVariables()
	vars.Env = map[string]string{"BASE": "1"}

	restoreOuter := vars.ScopeProcessEnv([]string{"BASE=1", "OUTER_CRED=a"})
	restoreInner := vars.ScopeProcessEnv([]string{"BASE=1", "OUTER_CRED=a", "INNER_CRED=b"})
	vars.SetProcessEnv("EXPORTED", "x")
	restoreInner()
	assert.Equal(t, map[string]string{"BASE": "1", "OUTER_CRED": "a", "EXPORTED": "x"}, vars.Env, "the inner scope drops only its own credentials")

	restoreOuter()
	assert.Equal(t, map[string]string{"BASE": "1", "EXPORTED": "x"}, vars.Env, "the outer scope drops its credentials and keeps the export")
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

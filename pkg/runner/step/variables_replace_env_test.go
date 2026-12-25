package step

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// templateEnvOf returns the environment Go templates see.
func templateEnvOf(t *testing.T, vars *Variables) map[string]string {
	t.Helper()
	env, ok := vars.TemplateData()["env"].(map[string]string)
	require.True(t, ok, "template data exposes env as a string map")
	return env
}

// TestReplaceEnvDropsThePreviousStepEnvironment checks that a value an earlier step's environment
// set (an identity's credentials, say) is gone from both the process and the template environment.
func TestReplaceEnvDropsThePreviousStepEnvironment(t *testing.T) {
	vars := NewVariables()
	vars.ReplaceEnv(map[string]string{"BASE": "1", "AWS_SECRET_ACCESS_KEY": "earlier"})
	require.Equal(t, "earlier", templateEnvOf(t, vars)["AWS_SECRET_ACCESS_KEY"])

	vars.ReplaceEnv(map[string]string{"BASE": "1"})

	assert.Equal(t, map[string]string{"BASE": "1"}, vars.Env)
	assert.Equal(t, map[string]string{"BASE": "1"}, templateEnvOf(t, vars))
}

// TestReplaceEnvKeepsTemplateOnlyValues checks that a value an env step published only for
// templates (export: false) survives the next step's environment, and that a step environment
// setting the same key wins for that step only.
func TestReplaceEnvKeepsTemplateOnlyValues(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateEnv("REGION", "use1")
	vars.SetTemplateEnv("MODE", "template")

	vars.ReplaceEnv(map[string]string{"BASE": "1", "MODE": "process"})

	assert.Equal(t, map[string]string{"BASE": "1", "MODE": "process"}, vars.Env, "a template-only value never reaches subprocesses")
	assert.Equal(t, map[string]string{"BASE": "1", "REGION": "use1", "MODE": "process"}, templateEnvOf(t, vars))

	// The next step's environment does not set MODE, so the published value is back.
	vars.ReplaceEnv(map[string]string{"BASE": "1"})
	assert.Equal(t, map[string]string{"BASE": "1", "REGION": "use1", "MODE": "template"}, templateEnvOf(t, vars))
}

// TestResetEnvKeepsTemplateOnlyValuesAboveTheBase checks that at step start a value an env step
// published for templates wins over the same key in the base environment, the way it did when
// the env step ran, and that the process environment keeps the base value.
func TestResetEnvKeepsTemplateOnlyValuesAboveTheBase(t *testing.T) {
	vars := NewVariables()
	vars.ResetEnv(map[string]string{"BASE": "1", "REGION": "base"})
	vars.SetTemplateEnv("REGION", "published")
	require.Equal(t, "published", templateEnvOf(t, vars)["REGION"])

	vars.ResetEnv(map[string]string{"BASE": "1", "REGION": "base"})

	assert.Equal(t, map[string]string{"BASE": "1", "REGION": "published"}, templateEnvOf(t, vars))
	assert.Equal(t, map[string]string{"BASE": "1", "REGION": "base"}, vars.Env, "a template-only value never reaches subprocesses")
}

// TestResetEnvDropsThePreviousStepEnvironment checks that ResetEnv, like ReplaceEnv, leaves no
// value an earlier step's environment set.
func TestResetEnvDropsThePreviousStepEnvironment(t *testing.T) {
	vars := NewVariables()
	vars.ReplaceEnv(map[string]string{"BASE": "1", "AWS_SECRET_ACCESS_KEY": "earlier"})

	vars.ResetEnv(map[string]string{"BASE": "1"})

	assert.Equal(t, map[string]string{"BASE": "1"}, vars.Env)
	assert.Equal(t, map[string]string{"BASE": "1"}, templateEnvOf(t, vars))
}

// TestSetEnvEndsTemplateOnlyValue checks that a key the process environment set is no longer kept
// as template-only.
func TestSetEnvEndsTemplateOnlyValue(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateEnv("TOKEN", "template")
	vars.SetEnv("TOKEN", "process")

	vars.ReplaceEnv(map[string]string{"BASE": "1"})

	assert.NotContains(t, templateEnvOf(t, vars), "TOKEN")
}

// TestCloneKeepsTemplateOnlyValuesIsolated checks that a branch's template-only values are its own.
func TestCloneKeepsTemplateOnlyValuesIsolated(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateEnv("REGION", "use1")
	branch := vars.Clone()
	branch.SetEnv("REGION", "branch")

	vars.ReplaceEnv(map[string]string{"BASE": "1"})
	branch.ReplaceEnv(map[string]string{"BASE": "1"})

	assert.Equal(t, "use1", templateEnvOf(t, vars)["REGION"], "the branch must not change the parent's template-only values")
	assert.NotContains(t, templateEnvOf(t, branch), "REGION")
}

// TestCloneKeepsTemplateOnlyValuesFromTheParent checks the other direction: a value the parent
// publishes after Clone does not reach the clone.
func TestCloneKeepsTemplateOnlyValuesFromTheParent(t *testing.T) {
	vars := NewVariables()
	vars.SetTemplateEnv("REGION", "use1")
	branch := vars.Clone()
	vars.SetTemplateEnv("REGION", "parent")
	vars.SetTemplateEnv("ZONE", "a")

	vars.ReplaceEnv(map[string]string{"BASE": "1"})
	branch.ReplaceEnv(map[string]string{"BASE": "1"})

	assert.Equal(t, map[string]string{"BASE": "1", "REGION": "use1"}, templateEnvOf(t, branch), "the parent must not change the clone's template-only values")
	assert.Equal(t, map[string]string{"BASE": "1", "REGION": "parent", "ZONE": "a"}, templateEnvOf(t, vars))
}

package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	stepPkg "github.com/cloudposse/atmos/pkg/runner/step"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestPrepareExtendedStepExecutorReplacesStepEnv checks that a step without an identity does not
// inherit credential variables an earlier step's identity prepared in the run's executor.
func TestPrepareExtendedStepExecutorReplacesStepEnv(t *testing.T) {
	executor := stepPkg.NewStepExecutor()
	manager := authtypes.NewMockAuthManager(gomock.NewController(t))
	workflow := &schema.WorkflowDefinition{}

	recovery := prepareExtendedStepExecutor(workflow, []string{"BASE=1", "AWS_SECRET_ACCESS_KEY=recovery"}, extendedStepOptions{
		Executor: executor, AuthManager: manager, Identity: "prod", EnvironmentIdentity: "prod",
	})
	require.Equal(t, "recovery", recovery.Env["AWS_SECRET_ACCESS_KEY"], "the identity step runs with its credentials")

	script := prepareExtendedStepExecutor(workflow, []string{"BASE=1"}, extendedStepOptions{Executor: executor, AuthManager: manager})

	assert.NotContains(t, script.Env, "AWS_SECRET_ACCESS_KEY", "a later identity-free step must not keep another step's credentials")
	assert.Equal(t, "1", script.Env["BASE"])
	templateEnv, ok := script.TemplateData()["env"].(map[string]string)
	require.True(t, ok)
	assert.NotContains(t, templateEnv, "AWS_SECRET_ACCESS_KEY", "templates must not render another step's credentials either")
	assert.Equal(t, "1", templateEnv["BASE"])
}

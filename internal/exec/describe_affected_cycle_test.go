package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Reciprocal legacy settings.depends_on entries that name each other with an explicit stack
// must not recurse forever in describe affected --include-dependents. The expansion stops at
// the repeated (component, stack) pair. A chain that does not repeat still nests.
func TestAddDependentsToAffected_ExplicitStackCycleDoesNotRecurse(t *testing.T) {
	t.Run("reciprocal explicit stacks", func(t *testing.T) {
		atmosConfig := initExplicitStackProject(t, map[string]string{
			"ue1-dev.yaml": `
components:
  terraform:
    vpc:
      vars:
        namespace: acme
        environment: ue1
        stage: dev
      settings:
        depends_on:
          1:
            component: vpc
            stack: ue1-prod
`,
			"ue1-prod.yaml": `
components:
  terraform:
    vpc:
      vars:
        namespace: acme
        environment: ue1
        stage: prod
      settings:
        depends_on:
          1:
            component: vpc
            stack: ue1-dev
`,
		})

		affected := []schema.Affected{{
			Component:     "vpc",
			ComponentType: "terraform",
			Stack:         "ue1-dev",
		}}
		err := addDependentsToAffected(&atmosConfig, &affected, false, true, true, nil, "", nil, false, DescribeStacksErrorOptions{})
		require.NoError(t, err)
		require.Len(t, affected, 1)
		require.Len(t, affected[0].Dependents, 1)
		prod := affected[0].Dependents[0]
		require.Equal(t, "vpc", prod.Component)
		require.Equal(t, "ue1-prod", prod.Stack)
		require.Len(t, prod.Dependents, 1)
		require.Equal(t, "vpc", prod.Dependents[0].Component)
		require.Equal(t, "ue1-dev", prod.Dependents[0].Stack)
		require.Empty(t, prod.Dependents[0].Dependents)
	})

	t.Run("acyclic explicit stack chain still nests", func(t *testing.T) {
		atmosConfig := initExplicitStackProject(t, map[string]string{
			"ue1-dev.yaml": `
components:
  terraform:
    vpc:
      vars:
        namespace: acme
        environment: ue1
        stage: dev
`,
			"ue1-prod.yaml": `
components:
  terraform:
    app:
      vars:
        namespace: acme
        environment: ue1
        stage: prod
      settings:
        depends_on:
          1:
            component: vpc
            stack: ue1-dev
`,
			"ue1-staging.yaml": `
components:
  terraform:
    db:
      vars:
        namespace: acme
        environment: ue1
        stage: staging
      settings:
        depends_on:
          1:
            component: app
            stack: ue1-prod
`,
		})

		affected := []schema.Affected{{
			Component:     "vpc",
			ComponentType: "terraform",
			Stack:         "ue1-dev",
		}}
		err := addDependentsToAffected(&atmosConfig, &affected, false, true, true, nil, "", nil, false, DescribeStacksErrorOptions{})
		require.NoError(t, err)
		require.Len(t, affected[0].Dependents, 1)
		app := affected[0].Dependents[0]
		require.Equal(t, "app", app.Component)
		require.Equal(t, "ue1-prod", app.Stack)
		require.Len(t, app.Dependents, 1)
		require.Equal(t, "db", app.Dependents[0].Component)
		require.Equal(t, "ue1-staging", app.Dependents[0].Stack)
		require.Empty(t, app.Dependents[0].Dependents)
	})
}

func initExplicitStackProject(t *testing.T, stacks map[string]string) schema.AtmosConfiguration {
	t.Helper()

	root := t.TempDir()
	stacksDir := filepath.Join(root, "stacks")
	require.NoError(t, os.MkdirAll(stacksDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(`
base_path: .
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths:
    - "**/*"
`), 0o644))
	for name, body := range stacks {
		require.NoError(t, os.WriteFile(filepath.Join(stacksDir, name), []byte(body), 0o644))
	}

	t.Chdir(root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	t.Setenv("ATMOS_BASE_PATH", "")

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, true)
	require.NoError(t, err)
	return atmosConfig
}

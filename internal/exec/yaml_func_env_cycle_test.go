package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

const envReferencesAtmosYAML = `base_path: "./"
components:
  terraform:
    base_path: "components/terraform"
stacks:
  base_path: "stacks"
  included_paths: ["deploy/**/*"]
  name_template: "{{ .vars.stage }}"
`

// writeEnvReferencesProject writes a project with one component whose env section is envSection.
func writeEnvReferencesProject(t *testing.T, envSection string) {
	t.Helper()
	dir := t.TempDir()
	stack := "vars:\n  stage: dev\ncomponents:\n  terraform:\n    app:\n      vars:\n        from_env: !env FIRST\n      env:\n" + envSection
	files := map[string]string{
		"atmos.yaml": envReferencesAtmosYAML,
		filepath.Join("stacks", "deploy", "dev.yaml"):              stack,
		filepath.Join("components", "terraform", "app", "main.tf"): "",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	t.Chdir(dir)
}

// TestEnvReferences_Cycle verifies that !env references between env entries that form a cycle fail
// with an error naming the chain instead of recursing without end. The env entries are evaluated in
// map order, so the chain may start at any entry of the cycle.
func TestEnvReferences_Cycle(t *testing.T) {
	tests := []struct {
		name       string
		env        string
		wantChains []string
	}{
		{
			name:       "two entries reference each other",
			env:        "        FIRST: !env SECOND\n        SECOND: !env FIRST\n",
			wantChains: []string{"FIRST -> SECOND -> FIRST", "SECOND -> FIRST -> SECOND"},
		},
		{name: "entry references itself", env: "        FIRST: !env FIRST\n", wantChains: []string{"FIRST -> FIRST"}},
		{
			name: "longer chain returns to its start",
			env:  "        FIRST: !env SECOND\n        SECOND: !env THIRD\n        THIRD: !env FIRST\n",
			wantChains: []string{
				"FIRST -> SECOND -> THIRD -> FIRST",
				"SECOND -> THIRD -> FIRST -> SECOND",
				"THIRD -> FIRST -> SECOND -> THIRD",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateUserDirs(t)
			writeEnvReferencesProject(t, tc.env)

			_, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
				Component: "app", Stack: "dev", ProcessTemplates: true, ProcessYamlFunctions: true,
			})

			require.Error(t, err)
			assert.ErrorIs(t, err, errUtils.ErrYamlFuncEnvCycle)
			assert.True(t, containsAny(err.Error(), tc.wantChains), "error %q names none of %v", err.Error(), tc.wantChains)
		})
	}
}

// TestEnvReferences_ChainResolves verifies that a chain of !env references without a cycle still
// resolves to the value at its end, both in the env section and in vars.
func TestEnvReferences_ChainResolves(t *testing.T) {
	isolateUserDirs(t)
	writeEnvReferencesProject(t, "        FIRST: !env SECOND\n        SECOND: !env THIRD\n        THIRD: end-of-chain\n        OTHER: !env FIRST\n")

	section, err := ExecuteDescribeComponent(&ExecuteDescribeComponentParams{
		Component: "app", Stack: "dev", ProcessTemplates: true, ProcessYamlFunctions: true,
	})

	require.NoError(t, err)
	vars, ok := section["vars"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "end-of-chain", vars["from_env"])
	env, ok := section["env"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "end-of-chain", env["FIRST"])
	assert.Equal(t, "end-of-chain", env["OTHER"])
}

// containsAny reports whether s contains any of the candidates.
func containsAny(s string, candidates []string) bool {
	for _, candidate := range candidates {
		if strings.Contains(s, candidate) {
			return true
		}
	}
	return false
}

// TestEnvReferences_NestedReferencesAreAdmittedByOrigin verifies every link of an !env chain is checked
// against the policy with the origin of the value that holds it: a local reference whose value is a remote
// reference must not return the remote reference's variable when remote env calls are denied.
func TestEnvReferences_NestedReferencesAreAdmittedByOrigin(t *testing.T) {
	templatePolicy(t, "function", "input.name == 'env' && input.provenance == 'remote'", nil)
	guard.ResetOrigins()
	t.Cleanup(guard.ResetOrigins)

	local := guard.Origin{Provenance: "local", SourceFile: "stacks/deploy/dev.yaml"}
	remote := guard.Origin{Provenance: "remote", SourceFile: "https://example.com/dev.yaml"}
	// PUBLIC is declared by a local manifest and holds a reference to SECRET declared by a remote manifest.
	outer := yamlsource.Source{Tag: "!env", Argument: "PUBLIC"}.Encode()
	nested := yamlsource.Source{Tag: "!env", Argument: "SECRET"}.Encode()
	guard.RememberValue(outer, local)
	guard.RememberValue(nested, remote)
	stackInfo := &schema.ConfigAndStacksInfo{ComponentEnvSection: map[string]any{"PUBLIC": nested, "SECRET": "secret-value"}}

	_, err := processCustomTagsWithContext(&schema.AtmosConfiguration{}, outer, "dev", nil, nil, stackInfo)
	require.Error(t, err, "the remote link of the chain is denied")
	assert.NotContains(t, err.Error(), "secret-value")

	// A chain of local values is admitted and resolves.
	guard.ResetOrigins()
	guard.RememberValue(outer, local)
	guard.RememberValue(nested, local)
	got, err := processCustomTagsWithContext(&schema.AtmosConfiguration{}, outer, "dev", nil, nil, stackInfo)
	require.NoError(t, err)
	assert.Equal(t, "secret-value", got)
}

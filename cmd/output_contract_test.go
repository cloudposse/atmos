package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/component/output"
)

// The mandatory keys of every component type, as defined in data-model.md (FR-002, SC-002).
// Terraform publishes its root module outputs and Ansible the keys of the user's command, so Atmos
// declares none for them.
var expectedOutputContracts = map[string]struct {
	identifying []string
	metadata    []string
}{
	"container":  {identifying: []string{"image", "digest"}, metadata: []string{"built_at", "commit", "tags"}},
	"packer":     {identifying: []string{"artifact_id"}, metadata: []string{"built_at", "commit", "tags"}},
	"helm":       {identifying: []string{"release", "namespace", "revision"}},
	"helmfile":   {identifying: []string{"release", "namespace", "revision"}},
	"kubernetes": {identifying: []string{"namespace", "resources"}},
	"terraform":  {},
	"ansible":    {},
}

func TestEveryComponentTypeHasAnOutputReader(t *testing.T) {
	types := output.Default().Types()
	require.Len(t, types, len(expectedOutputContracts), "all seven types register a reader: %v", types)

	for name, want := range expectedOutputContracts {
		t.Run(name, func(t *testing.T) {
			reader, err := output.Default().ReaderFor(name)
			require.NoError(t, err)

			contract := reader.Contract()
			assert.Equal(t, name, contract.Type)
			assert.ElementsMatch(t, want.identifying, contract.Identifying)
			assert.ElementsMatch(t, want.metadata, contract.Metadata)
		})
	}
}

// Negative path: a type that is not registered is an error that lists the registered types.
func TestOutputReaderForUnknownTypeListsTheRegisteredTypes(t *testing.T) {
	_, err := output.Default().ReaderFor("cloudformation")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "helmfile")
}

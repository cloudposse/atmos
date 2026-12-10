package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

// outputRefStacks builds one stack with a container source and a Terraform reader. The reader reads
// the image of the source through `!stack.output`.
func outputRefStacks(sourceImage, readerNote string) map[string]any {
	return map[string]any{
		"dev": map[string]any{
			"components": map[string]any{
				"container": map[string]any{
					"app-image": map[string]any{"image": sourceImage},
				},
				"terraform": map[string]any{
					"app": map[string]any{
						"vars": map[string]any{
							"image": yamlsource.Source{Tag: "!stack.output", Argument: "app-image image"}.Encode(),
							"note":  readerNote,
						},
					},
				},
			},
		},
	}
}

func affectedNamesForOutputRefs(t *testing.T, local, remote map[string]any) []string {
	t.Helper()
	atmosConfig := &schema.AtmosConfiguration{
		Components: schema.Components{
			Terraform: schema.Terraform{BasePath: "components/terraform"},
		},
	}
	affected, err := findAffected(&local, &remote, atmosConfig, nil, false, false, "", AffectedFilter{}, "")
	require.NoError(t, err)

	names := make([]string, 0, len(affected))
	for i := range affected {
		names = append(names, affected[i].ComponentType+"/"+affected[i].Component)
	}
	return names
}

// A reader of an output is not affected by a change of its source when nothing in the reader's own
// configuration changed. It is affected only through a declared dependency (FR-011).
func TestFindAffected_OutputReferenceAloneDoesNotAffectTheReader(t *testing.T) {
	remote := outputRefStacks("registry/app:1.0", "same")
	local := outputRefStacks("registry/app:2.0", "same") // The source changed.

	names := affectedNamesForOutputRefs(t, local, remote)
	assert.NotContains(t, names, "terraform/app", "the output reference creates no dependency")
}

// Control: the reader is affected when its own configuration changes, so the test above is not
// passing because affected detection ignores the reader.
func TestFindAffected_ReaderIsAffectedByItsOwnChange(t *testing.T) {
	remote := outputRefStacks("registry/app:1.0", "before")
	local := outputRefStacks("registry/app:1.0", "after")

	names := affectedNamesForOutputRefs(t, local, remote)
	assert.Contains(t, names, "terraform/app")
}

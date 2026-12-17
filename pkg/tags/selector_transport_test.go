package tags

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
)

// transported returns a YAML function in the loader's internal form, as metadata
// values reach the selector check on editions with explicit YAML tags.
func transported(tag, argument string) string {
	return yamlsource.Source{Tag: tag, Argument: argument}.Encode()
}

// Forbidden YAML functions are rejected whether they arrive as "!tag argument"
// text or in the loader's internal form, whole or interpolated into a string.
func TestValidateSelectorValue_TransportedFunctions(t *testing.T) {
	tests := []struct {
		name      string
		value     any
		construct string
	}{
		{name: "cloudformation output tag", value: []any{transported("!aws.cloudformation.output", "vpc VpcId")}, construct: "!aws.cloudformation.output"},
		{name: "terraform output label", value: map[string]any{"vpc": transported("!terraform.output", "vpc vpc_id")}, construct: "!terraform.output"},
		{name: "interpolated store", value: []any{"tier-" + transported("!store", "ssm tier")}, construct: "!store"},
		{name: "sequence argument", value: []any{yamlsource.Source{Tag: "!terraform.state", Argument: "[vpc, id]", Sequence: true}.Encode()}, construct: "!terraform.state"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSelectorValue("metadata.tags", tt.value, "", "")
			require.Error(t, err)
			assert.ErrorIs(t, err, errUtils.ErrForbiddenSelectorFunction)
			construct, ok := errUtils.GetContext(err, "construct")
			require.True(t, ok)
			assert.Equal(t, tt.construct, construct)
		})
	}
}

// Local functions stay allowed in their internal form.
func TestValidateSelectorValue_TransportedLocalFunctionsAllowed(t *testing.T) {
	for _, value := range []any{
		[]any{transported("!env", "TIER")},
		map[string]any{"preview": transported("!ci.labels", "preview")},
		[]any{"plain", transported("!include", "tags.yaml")},
	} {
		require.NoError(t, ValidateSelectorValue("metadata.labels", value, "", ""))
	}
}

package exec

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/degradation"
	"github.com/cloudposse/atmos/pkg/schema"
)

// editionBeforeInaccessibleStateDegradation pins a project to before the journal entry for
// degradeInaccessibleStateBehavior, so it must keep the old (fatal) behavior.
const editionBeforeInaccessibleStateDegradation = "2026-11-01"

// inaccessibleStateError has the shape GetTerraformState returns when the S3 backend refused
// the read: ErrReadTerraformState wrapping the backend error, which carries
// ErrTerraformStateInaccessible.
func inaccessibleStateError() error {
	backendErr := fmt.Errorf("%w: %w", errUtils.ErrGetObjectFromS3,
		errors.Join(errUtils.ErrTerraformStateInaccessible, errors.New("operation error S3: GetObject, StatusCode: 403, api error AccessDenied: Access Denied")))
	return fmt.Errorf("%w for component `vpc` in stack `prod`\nin YAML function: `!terraform.state vpc prod bucket_name`\n%w",
		errUtils.ErrReadTerraformState, backendErr)
}

func TestIsRecoverableInWarnMode_InaccessibleState(t *testing.T) {
	tests := []struct {
		name     string
		edition  string
		err      error
		expected bool
	}{
		{name: "current edition degrades access denied", edition: "", err: inaccessibleStateError(), expected: true},
		{name: "edition on the change date degrades", edition: "2026-12-02", err: inaccessibleStateError(), expected: true},
		{name: "earlier edition keeps access denied fatal", edition: editionBeforeInaccessibleStateDegradation, err: inaccessibleStateError(), expected: false},
		{
			name:     "unclassified backend failure stays fatal in the current edition",
			edition:  "",
			err:      fmt.Errorf("%w: %w", errUtils.ErrReadTerraformState, errUtils.ErrGetObjectFromS3),
			expected: false,
		},
		{
			name:     "missing static output stays fatal in the current edition",
			edition:  "",
			err:      fmt.Errorf("%w: %w `id`", errUtils.ErrReadTerraformState, errUtils.ErrStaticRemoteStateOutputMissing),
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, isRecoverableInWarnMode(&schema.AtmosConfiguration{Edition: tt.edition}, tt.err))
		})
	}
}

func TestIsRecoverableInWarnMode_NilConfigUsesCurrentEdition(t *testing.T) {
	assert.True(t, isRecoverableInWarnMode(nil, inaccessibleStateError()))
}

func TestDegradesInaccessibleState_MalformedPinKeepsOldBehavior(t *testing.T) {
	assert.False(t, degradesInaccessibleState(&schema.AtmosConfiguration{Edition: "not-a-date"}))
}

// processInaccessibleState runs one `!terraform.state` read that the backend refuses, in warn
// mode when warn is true and strict mode otherwise.
func processInaccessibleState(t *testing.T, edition string, warn bool) (schema.AtmosSectionMapType, []DegradationWarning, error) {
	t.Helper()
	ctrl := gomock.NewController(t)
	mockStateGetter := NewMockTerraformStateGetter(ctrl)
	originalGetter := stateGetter
	stateGetter = mockStateGetter
	t.Cleanup(func() { stateGetter = originalGetter })

	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir(), Edition: edition}
	mockStateGetter.EXPECT().
		GetState(atmosConfig, gomock.Any(), "prod", "vpc", "bucket_name", false, gomock.Any(), gomock.Any()).
		Return(nil, inaccessibleStateError()).
		Times(1)

	input := explicitYAMLFunctionsForTest(schema.AtmosSectionMapType{
		"bucket":  `!terraform.state vpc prod bucket_name`,
		"sibling": "unaffected-value",
	})
	stackInfo := &schema.ConfigAndStacksInfo{Component: "app", Stack: "dev"}

	if !warn {
		result, err := ProcessCustomYamlTags(atmosConfig, input, "dev", nil, stackInfo)
		return result, nil, err
	}
	var warnings []DegradationWarning
	result, err := ProcessCustomYamlTagsLenient(atmosConfig, input, "dev", nil, stackInfo, func(w DegradationWarning) {
		warnings = append(warnings, w)
	})
	return result, warnings, err
}

func TestProcessCustomYamlTagsLenient_InaccessibleState_WarnDegrades(t *testing.T) {
	result, warnings, err := processInaccessibleState(t, "", true)

	require.NoError(t, err)
	assert.Equal(t, degradation.AtmosComputedValue{}, result["bucket"])
	assert.Equal(t, "unaffected-value", result["sibling"])
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0].Reason, "AccessDenied")
}

func TestProcessCustomYamlTagsLenient_InaccessibleState_EarlierEditionFails(t *testing.T) {
	result, warnings, err := processInaccessibleState(t, editionBeforeInaccessibleStateDegradation, true)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
	assert.Nil(t, result)
	assert.Empty(t, warnings)
}

func TestProcessCustomYamlTags_InaccessibleState_StrictFails(t *testing.T) {
	result, _, err := processInaccessibleState(t, "", false)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrTerraformStateInaccessible)
	assert.ErrorIs(t, err, errUtils.ErrReadTerraformState)
	assert.Nil(t, result)
}

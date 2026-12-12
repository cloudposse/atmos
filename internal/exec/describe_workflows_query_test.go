package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// newQueryTestDescribeWorkflowsExec returns an executor with fixed workflow data and a printer
// that records what it is given, so the query step can be tested without files or a terminal.
func newQueryTestDescribeWorkflowsExec(printed *any) *describeWorkflowsExec {
	return &describeWorkflowsExec{
		executeDescribeWorkflows: func(schema.AtmosConfiguration) ([]schema.DescribeWorkflowsItem, map[string][]string, map[string]schema.WorkflowManifest, error) {
			list := []schema.DescribeWorkflowsItem{
				{File: "deploy.yaml", Workflow: "plan-all"},
				{File: "deploy.yaml", Workflow: "apply-all"},
			}
			return list, map[string][]string{"deploy.yaml": {"plan-all", "apply-all"}}, nil, nil
		},
		IsTTYSupportForStdout: func() bool { return false },
		printOrWriteToFile: func(_ *schema.AtmosConfiguration, _, _ string, data any) error {
			*printed = data
			return nil
		},
	}
}

func TestDescribeWorkflowsExecuteAppliesQuery(t *testing.T) {
	var printed any
	d := newQueryTestDescribeWorkflowsExec(&printed)

	err := d.Execute(&schema.AtmosConfiguration{}, &DescribeWorkflowsArgs{Format: "yaml", OutputType: "map", Query: `.["deploy.yaml"][1]`})
	require.NoError(t, err)
	assert.Equal(t, "apply-all", printed)
}

func TestDescribeWorkflowsExecuteReturnsQueryErrors(t *testing.T) {
	var printed any
	d := newQueryTestDescribeWorkflowsExec(&printed)

	err := d.Execute(&schema.AtmosConfiguration{}, &DescribeWorkflowsArgs{Format: "yaml", OutputType: "list", Query: ".[] |||"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrYqEvaluation)
	assert.Nil(t, printed, "nothing is printed when the query fails")
}

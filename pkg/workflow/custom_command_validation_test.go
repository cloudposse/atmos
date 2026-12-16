package workflow

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guard for the schema fields these tests set.
var _ = schema.WorkflowStep{BackgroundAsync: true, Ready: &schema.StepReady{}, Background: ""}

func TestValidateCustomCommandSteps(t *testing.T) {
	ready := &schema.StepReady{Output: []string{"up"}}
	tests := []struct {
		name      string
		steps     []schema.WorkflowStep
		wantField string
		wantStep  string
	}{
		{"foreground steps pass", []schema.WorkflowStep{{Name: "a", Type: "shell"}, {Type: "shell", Background: "blue"}}, "", ""},
		{"background true", []schema.WorkflowStep{{Name: "ok", Type: "shell"}, {Name: "server", Type: "shell", BackgroundAsync: true}}, "background: true", "server"},
		{"ready without background", []schema.WorkflowStep{{Type: "shell", Ready: ready}}, "ready", "#1"},
		{"nested in a control step", []schema.WorkflowStep{{Name: "group", Type: "parallel", Steps: []schema.WorkflowStep{{Name: "svc", Type: "shell", BackgroundAsync: true, Ready: ready}}}}, "background: true", "svc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateCustomCommandSteps("deploy", tt.steps)
			if tt.wantField == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errUtils.ErrCustomCommandStepUnsupported)
			// CI runners advertise color and the formatter wraps lines, so compare plain, single-spaced text.
			formatted := strings.Join(strings.Fields(ansi.Strip(errUtils.Format(err, errUtils.DefaultFormatterConfig()))), " ")
			assert.Contains(t, formatted, "step "+tt.wantStep+" sets "+tt.wantField)
			assert.Contains(t, formatted, "deploy")
			assert.Contains(t, formatted, "supported in workflows")
		})
	}
}

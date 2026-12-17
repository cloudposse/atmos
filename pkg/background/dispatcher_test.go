package background

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// recordingRunner is a Runner test double that records the steps it started.
type recordingRunner struct {
	started []string
}

func (r *recordingRunner) Start(_ context.Context, step *schema.WorkflowStep, _ []string) (Handle, error) {
	r.started = append(r.started, step.Name)
	return &fakeHandle{name: step.Name}, nil
}

func TestDispatcher_RoutesByStepType(t *testing.T) {
	containers, shells := &recordingRunner{}, &recordingRunner{}
	d := NewDispatcher(map[string]Runner{"container": containers, "shell": shells})

	h, err := d.Start(context.Background(), &schema.WorkflowStep{Name: "db", Type: "container"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "db", h.Name())
	_, err = d.Start(context.Background(), &schema.WorkflowStep{Name: "forward", Type: " shell "}, nil)
	require.NoError(t, err)

	assert.Equal(t, []string{"db"}, containers.started)
	assert.Equal(t, []string{"forward"}, shells.started)
}

func TestDispatcher_UnknownTypeFails(t *testing.T) {
	d := NewDispatcher(map[string]Runner{"shell": &recordingRunner{}, "container": &recordingRunner{}})
	_, err := d.Start(context.Background(), &schema.WorkflowStep{Name: "x", Type: "atmos"}, nil)
	require.ErrorIs(t, err, errUtils.ErrBackgroundInvalid)
	assert.Contains(t, errUtils.AllHints(err)[0], "container, shell")
}

func TestDispatcher_CopiesRunners(t *testing.T) {
	runners := map[string]Runner{"shell": &recordingRunner{}}
	d := NewDispatcher(runners)
	delete(runners, "shell")
	_, err := d.Start(context.Background(), &schema.WorkflowStep{Name: "x", Type: "shell"}, nil)
	require.NoError(t, err)
}

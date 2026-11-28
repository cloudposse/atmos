package cloudformation

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/hooks"
	iolib "github.com/cloudposse/atmos/pkg/io"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// changesetHookEvents are the four canonical changeset lifecycle events, in the
// order the fixture below declares their marker hooks.
var changesetHookEvents = []hooks.HookEvent{
	hooks.BeforeAwsCloudFormationChangesetCreate,
	hooks.AfterAwsCloudFormationChangesetCreate,
	hooks.BeforeAwsCloudFormationChangesetExecute,
	hooks.AfterAwsCloudFormationChangesetExecute,
}

// writeChangesetHookFixture writes a project whose component declares one command hook per
// changeset event. Under a dry run the hook dispatcher previews each matching hook instead of
// executing it, so a test can tell exactly which events dispatched by reading the previews.
func writeChangesetHookFixture(t *testing.T, root string) {
	t.Helper()

	exe, err := os.Executable()
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(root, "stacks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "components", "cloudformation", "vpc"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(`base_path: "./"
components:
  aws/cloudformation:
    base_path: "components/cloudformation"
stacks:
  base_path: "stacks"
  included_paths:
    - "**/*"
  name_pattern: "{stage}"
schemas: {}
logs:
  level: Info
`), 0o644))

	hooksYAML := ""
	for i, event := range changesetHookEvents {
		hooksYAML += fmt.Sprintf(`        %s:
          events:
            - %s
          kind: command
          command: %s
          args: ["-test.run", "^$"]
`, markerHookName(i), event, exe)
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "stacks", "test.yaml"), []byte(`vars:
  stage: test
components:
  aws/cloudformation:
    vpc:
      hooks:
`+hooksYAML), 0o644))
}

// markerHookName is the name of the fixture hook bound to the i-th changeset event.
func markerHookName(i int) string { return fmt.Sprintf("marker-%d", i) }

// captureHookPreviews routes the UI channel to a buffer for the test and returns it. The hook
// dispatcher reports each hook a dry run would have fired on that channel.
func captureHookPreviews(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	ioCtx, err := iolib.NewContext(iolib.WithStreams(&bufferStreams{buf: &buf}))
	require.NoError(t, err)
	ui.InitFormatter(ioCtx)
	t.Cleanup(func() {
		restored, err := iolib.NewContext()
		require.NoError(t, err)
		ui.InitFormatter(restored)
	})
	return &buf
}

// bufferStreams is an io.Streams whose error and raw error streams write to buf.
type bufferStreams struct{ buf *bytes.Buffer }

func (s *bufferStreams) Input() io.Reader     { return strings.NewReader("") }
func (s *bufferStreams) Output() io.Writer    { return io.Discard }
func (s *bufferStreams) Error() io.Writer     { return s.buf }
func (s *bufferStreams) RawOutput() io.Writer { return io.Discard }
func (s *bufferStreams) RawError() io.Writer  { return s.buf }

// previewedChangesetEvents returns the changeset events whose marker hook the dry run previewed.
func previewedChangesetEvents(output string) []hooks.HookEvent {
	var fired []hooks.HookEvent
	for i, event := range changesetHookEvents {
		line := fmt.Sprintf("Hook preview (not executed): %s (kind command, event %s)", markerHookName(i), event.Normalize())
		if strings.Contains(output, line) {
			fired = append(fired, event)
		}
	}
	return fired
}

// The before/after changeset events must dispatch through runWithHooks for
// changeset create and execute, and must stay silent for every other
// operation, including changeset list/delete, validate, render, and output.
// A dry run reaches the real hook dispatch (getHooks, RunAll, the CI hook) but
// stops runOperation before any AWS call, so no client is needed. The dispatcher does not
// execute command hooks in a dry run; it previews each one that matches the event, so the
// test reads those previews to learn which events dispatched.
func TestRunWithHooks_ChangesetEventsDispatch(t *testing.T) {
	tests := []struct {
		operation Operation
		want      []hooks.HookEvent
	}{
		{OperationChangesetCreate, []hooks.HookEvent{hooks.BeforeAwsCloudFormationChangesetCreate, hooks.AfterAwsCloudFormationChangesetCreate}},
		{OperationChangesetExecute, []hooks.HookEvent{hooks.BeforeAwsCloudFormationChangesetExecute, hooks.AfterAwsCloudFormationChangesetExecute}},
		{OperationChangesetList, nil},
		{OperationChangesetDelete, nil},
		{OperationValidate, nil},
		{OperationRender, nil},
		{OperationOutput, nil},
		{OperationApply, nil},
		{OperationDiff, nil},
	}
	for _, tt := range tests {
		t.Run(string(tt.operation), func(t *testing.T) {
			root := t.TempDir()
			writeChangesetHookFixture(t, root)

			t.Chdir(root)
			info := schema.ConfigAndStacksInfo{ComponentFromArg: "vpc", Stack: "test", DryRun: true}
			loadedConfig, err := cfg.InitCliConfig(info, true)
			require.NoError(t, err)

			previews := captureHookPreviews(t)
			ctx := &component.ExecutionContext{}
			spec := &stackSpec{StackName: "vpc", TemplateBody: "AWSTemplateFormatVersion: '2010-09-09'"}
			require.NoError(t, runWithHooks(ctx, &loadedConfig, &info, tt.operation, preparedStack{spec: spec}))

			assert.Equal(t, tt.want, previewedChangesetEvents(previews.String()))
		})
	}
}

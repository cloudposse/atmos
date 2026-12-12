package cloudformation

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/hooks"
	"github.com/cloudposse/atmos/pkg/schema"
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

// observeHookPreviews records every hook the dispatcher previews during the test. A dry run
// previews each matching hook instead of executing it; observing the (name, kind, event) tuples
// avoids parsing UI output, whose formatting varies with the terminal and CI environment (color
// codes can split a preview line).
func observeHookPreviews(t *testing.T) *[]hookPreview {
	t.Helper()
	var (
		mu       sync.Mutex
		observed []hookPreview
	)
	restore := hooks.SetPreviewObserver(func(name, kind string, event hooks.HookEvent) {
		mu.Lock()
		defer mu.Unlock()
		observed = append(observed, hookPreview{name: name, kind: kind, event: event})
	})
	t.Cleanup(restore)
	return &observed
}

// hookPreview is one previewed hook.
type hookPreview struct {
	name, kind string
	event      hooks.HookEvent
}

// expectedPreviews returns the previews the fixture's marker hooks produce for the given events.
func expectedPreviews(events []hooks.HookEvent) []hookPreview {
	var want []hookPreview
	for _, event := range events {
		for i, declared := range changesetHookEvents {
			if declared == event {
				want = append(want, hookPreview{name: markerHookName(i), kind: "command", event: event})
			}
		}
	}
	return want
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

			previews := observeHookPreviews(t)
			ctx := &component.ExecutionContext{}
			spec := &stackSpec{StackName: "vpc", TemplateBody: "AWSTemplateFormatVersion: '2010-09-09'"}
			require.NoError(t, runWithHooks(ctx, &loadedConfig, &info, tt.operation, preparedStack{spec: spec}))

			assert.Equal(t, expectedPreviews(tt.want), *previews)
		})
	}
}

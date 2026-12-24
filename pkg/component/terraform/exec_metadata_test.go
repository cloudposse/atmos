package terraform

import (
	"testing"

	"github.com/stretchr/testify/assert"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component"
	"github.com/cloudposse/atmos/pkg/proexec"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestIsExecMetadataSyncSubcommand verifies that only terraform
// plan/apply/deploy are classified as synchronous for exec-metadata upload
// purposes (FR-007); every other terraform subcommand (validate, output,
// workspace, version, init, etc.) must remain fire-and-forget via the async
// default path only. The classification now lives in the shared
// proexec.IsSyncCommand predicate (research.md Decision 10) rather than a
// private copy in this package, so both cmd/root.go's async path and this
// package's sync path can never independently drift out of sync again.
func TestIsExecMetadataSyncSubcommand(t *testing.T) {
	tests := []struct {
		subCommand string
		expected   bool
	}{
		{"plan", true},
		{"apply", true},
		{"deploy", true},
		{"validate", false},
		{"output", false},
		{"workspace", false},
		{"version", false},
		{"init", false},
		{"destroy", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.subCommand, func(t *testing.T) {
			assert.Equal(t, tt.expected, proexec.IsSyncCommand("atmos terraform "+tt.subCommand))
		})
	}
}

// TestCaptureExecMetadataSync_NoOpOutsideCI verifies captureExecMetadataSync
// does not panic and returns promptly for both allowlisted and
// non-allowlisted subcommands when the CI+Pro gate is closed (the common
// case for local `atmos test` runs).
func TestCaptureExecMetadataSync_NoOpOutsideCI(t *testing.T) {
	t.Setenv("CI", "")

	atmosConfig := &schema.AtmosConfiguration{}

	for _, subCommand := range []string{"plan", "apply", "deploy", "validate", "output"} {
		assert.NotPanics(t, func() {
			captureExecMetadataSync(atmosConfig, subCommand, &schema.ConfigAndStacksInfo{}, execMetadataSyncParams{})
		})
	}
}

// TestCaptureExecMetadataSync_DeployReportedAsDeploy guards against a
// regression where captureExecMetadataSync would report a `deploy`
// invocation as `apply` if it ever read info.SubCommand after
// handleDeploySubcommand's in-place "deploy" -> "apply" rewrite instead of
// the subCommand value ExecuteTerraform captures up front. This test only
// asserts the function accepts "deploy" without panicking outside CI; the
// command-string correctness is covered by TestIsExecMetadataSyncSubcommand
// and the ExecuteTerraform-level wiring itself.
func TestCaptureExecMetadataSync_DeployReportedAsDeploy(t *testing.T) {
	t.Setenv("CI", "")

	atmosConfig := &schema.AtmosConfiguration{}
	assert.NotPanics(t, func() {
		captureExecMetadataSync(atmosConfig, "deploy", &schema.ConfigAndStacksInfo{}, execMetadataSyncParams{})
	})
}

// TestCaptureExecMetadataSync_ComponentAndFlags verifies captureExecMetadataSync
// accepts a populated ComponentFromArg without panicking when no invoking
// *cobra.Command is available (FR-003b) — the field-level mapping (component
// -> Args) itself is covered by pkg/proexec's buildRecord tests, which is
// where the actual DTO population happens.
func TestCaptureExecMetadataSync_ComponentAndFlags(t *testing.T) {
	t.Setenv("CI", "")

	atmosConfig := &schema.AtmosConfiguration{}
	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "cdn",
	}
	assert.NotPanics(t, func() {
		captureExecMetadataSync(atmosConfig, "plan", info, execMetadataSyncParams{})
	})
}

// TestCaptureExecMetadataSync_DefersRecordToCaller verifies a caller that owns the after-hooks gets
// the record held instead of sent, built once from the executor's result, and marked failed
// only when a required after-hook later fails.
func TestCaptureExecMetadataSync_DefersRecordToCaller(t *testing.T) {
	for _, tt := range []struct {
		name       string
		hookErr    error
		wantMarked int
	}{
		{name: "hooks succeeded", wantMarked: 0},
		{name: "required after-hook failed", hookErr: assert.AnError, wantMarked: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deferred := &component.DeferredExecMetadata{}
			parsed, marked := 0, 0
			data := map[string]any{"state": "in_sync"}

			captureExecMetadataSync(&schema.AtmosConfiguration{}, "apply", &schema.ConfigAndStacksInfo{ComponentFromArg: "vpc"}, execMetadataSyncParams{
				Parser: func(string, string, int, string) any {
					parsed++
					return data
				},
				Deferred:   deferred,
				MarkFailed: func(got any) { assert.Equal(t, data, got); marked++ },
			})
			assert.Equal(t, 1, parsed)
			assert.Equal(t, 0, marked, "nothing is marked before the hooks finish")

			assert.True(t, deferred.Flush(tt.hookErr))
			assert.Equal(t, tt.wantMarked, marked)
			assert.False(t, deferred.Flush(nil), "the record is sent once")
		})
	}
}

// TestCaptureExecMetadataSync_NothingHeldForNonSyncCommand verifies a command outside the
// synchronous allowlist leaves the holder empty.
func TestCaptureExecMetadataSync_NothingHeldForNonSyncCommand(t *testing.T) {
	deferred := &component.DeferredExecMetadata{}
	captureExecMetadataSync(&schema.AtmosConfiguration{}, "output", &schema.ConfigAndStacksInfo{}, execMetadataSyncParams{Deferred: deferred})
	assert.False(t, deferred.Flush(nil))
}

// TestCaptureExecMetadataSync_ExitCodeTwoFailureIsMarkedFailed verifies only the detailed plan's own
// exit 2 stays a "changes present" result: a prerequisite or other failure that exits 2 is marked
// failed, while a neutralized or detailed-plan result and any other exit code are left alone.
func TestCaptureExecMetadataSync_ExitCodeTwoFailureIsMarkedFailed(t *testing.T) {
	for _, tt := range []struct {
		name       string
		rawExit    int
		err        error
		wantMarked bool
	}{
		{name: "neutralized detailed plan result", rawExit: 2, err: nil},
		{name: "detailed plan changes error", rawExit: 2, err: &errUtils.DetailedPlanChangesError{}},
		{name: "prerequisite failure exiting 2", rawExit: 2, err: &errUtils.PrerequisiteError{}, wantMarked: true},
		{name: "other failure exiting 2", rawExit: 2, err: assert.AnError, wantMarked: true},
		{name: "exit 1 is classified by its code", rawExit: 1, err: assert.AnError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			marked := 0
			info := &schema.ConfigAndStacksInfo{ComponentFromArg: "vpc", ExecMetadataRawExitCode: tt.rawExit}
			captureExecMetadataSync(&schema.AtmosConfiguration{}, "plan", info, execMetadataSyncParams{
				Parser:     func(string, string, int, string) any { return map[string]any{} },
				Err:        tt.err,
				MarkFailed: func(any) { marked++ },
			})
			assert.Equal(t, tt.wantMarked, marked == 1)
		})
	}
}

package hooks

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/schema"
)

// stepBeforeOnFailureDate is the journal date of the hooks.step_before_on_failure transition.
const stepBeforeOnFailureDate = "2026-12-08"

func TestStepBeforeOnFailureJournalEntry(t *testing.T) {
	var found bool
	for _, entry := range edition.Journal() {
		if entry.Key == behaviorStepBeforeOnFailure {
			found = true
			assert.Equal(t, edition.KindBehavior, entry.Kind)
			assert.Equal(t, stepBeforeOnFailureDate, entry.Date)
		}
	}
	require.True(t, found, "the journal records the transition")
}

func TestDefaultOnFailure(t *testing.T) {
	stepKind, ok := GetKind(stepKindName)
	require.True(t, ok)
	stepsKind, ok := GetKind(stepsKindName)
	require.True(t, ok)
	commandKind := &Kind{Name: "command", OnFailure: OnFailureWarn}
	failKind := &Kind{Name: "tfmigrate", OnFailure: OnFailureFail}
	ignoreStepKind := &Kind{Name: stepKindName, OnFailure: OnFailureIgnore}

	tests := []struct {
		name  string
		kind  *Kind
		event HookEvent
		pin   string
		want  string
	}{
		{name: "step before, unpinned fails", kind: stepKind, event: BeforeTerraformApply, want: OnFailureFail},
		{name: "steps before, unpinned fails", kind: stepsKind, event: BeforeTerraformApply, want: OnFailureFail},
		{name: "step before, pinned on the transition date fails", kind: stepKind, event: BeforeTerraformApply, pin: stepBeforeOnFailureDate, want: OnFailureFail},
		{name: "step before, pinned after the transition fails", kind: stepKind, event: BeforeTerraformApply, pin: "2027-01-01", want: OnFailureFail},
		{name: "step before, pinned the day before keeps warn", kind: stepKind, event: BeforeTerraformApply, pin: "2026-11-27", want: OnFailureWarn},
		{name: "steps before, pinned earlier keeps warn", kind: stepsKind, event: BeforeTerraformApply, pin: "2026-01-01", want: OnFailureWarn},
		{name: "step after, unpinned keeps warn", kind: stepKind, event: AfterTerraformApply, want: OnFailureWarn},
		{name: "steps after, pinned later keeps warn", kind: stepsKind, event: AfterTerraformApply, pin: "2027-01-01", want: OnFailureWarn},
		{name: "deploy alias normalizes to a before event", kind: stepKind, event: BeforeTerraformDeploy, want: OnFailureFail},
		{name: "command kind before is unchanged", kind: commandKind, event: BeforeTerraformApply, want: OnFailureWarn},
		{name: "fail kind after is unchanged", kind: failKind, event: AfterTerraformApply, want: OnFailureFail},
		{name: "a step kind with its own non-warn default is unchanged", kind: ignoreStepKind, event: BeforeTerraformApply, want: OnFailureIgnore},
		{name: "no kind defaults to warn", kind: nil, event: BeforeTerraformApply, want: OnFailureWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := defaultOnFailure(tt.kind, &Hook{}, tt.event, tt.pin)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDefaultOnFailureUsesHookKindWithoutRegisteredKind(t *testing.T) {
	got, err := defaultOnFailure(nil, &Hook{Kind: stepKindName}, BeforeTerraformApply, "")
	require.NoError(t, err)
	assert.Equal(t, OnFailureFail, got)
}

func TestDefaultOnFailureInvalidPin(t *testing.T) {
	stepKind, _ := GetKind(stepKindName)
	_, err := defaultOnFailure(stepKind, &Hook{}, BeforeTerraformApply, "not-a-date")
	require.Error(t, err)

	// A pin that cannot be parsed is only consulted where it matters: an after event never reads it.
	got, err := defaultOnFailure(stepKind, &Hook{}, AfterTerraformApply, "not-a-date")
	require.NoError(t, err)
	assert.Equal(t, OnFailureWarn, got)
}

func TestEffectiveOnFailureExplicitAlwaysWins(t *testing.T) {
	stepKind, _ := GetKind(stepKindName)
	for _, mode := range []string{OnFailureWarn, OnFailureFail, OnFailureIgnore} {
		for _, event := range []HookEvent{BeforeTerraformApply, AfterTerraformApply} {
			for _, pin := range []string{"", "2026-01-01"} {
				got, err := EffectiveOnFailure(&Hook{OnFailure: mode}, stepKind, event, pin)
				require.NoError(t, err)
				assert.Equal(t, mode, got, "explicit %s on %s with pin %q", mode, event, pin)
			}
		}
	}
	// An explicit value is returned without consulting the pin.
	got, err := EffectiveOnFailure(&Hook{OnFailure: OnFailureWarn}, stepKind, BeforeTerraformApply, "not-a-date")
	require.NoError(t, err)
	assert.Equal(t, OnFailureWarn, got)
}

func TestResolveDefaultsFor(t *testing.T) {
	stepKind, _ := GetKind(stepKindName)

	resolved, err := stepKind.ResolveDefaultsFor(&Hook{Kind: stepKindName}, BeforeTerraformApply, "")
	require.NoError(t, err)
	assert.Equal(t, OnFailureFail, resolved.OnFailure)

	resolved, err = stepKind.ResolveDefaultsFor(&Hook{Kind: stepKindName}, BeforeTerraformApply, "2026-01-01")
	require.NoError(t, err)
	assert.Equal(t, OnFailureWarn, resolved.OnFailure)

	resolved, err = stepKind.ResolveDefaultsFor(&Hook{Kind: stepKindName, OnFailure: OnFailureWarn}, BeforeTerraformApply, "")
	require.NoError(t, err)
	assert.Equal(t, OnFailureWarn, resolved.OnFailure, "an explicit value is never replaced")

	_, err = stepKind.ResolveDefaultsFor(&Hook{Kind: stepKindName}, BeforeTerraformApply, "not-a-date")
	require.Error(t, err)
}

// failingStepHook is a step hook whose step fails validation deterministically on every platform.
func failingStepHook(onFailure string) *Hook {
	return &Hook{Kind: stepKindName, Type: "log", OnFailure: onFailure, With: map[string]any{}}
}

func TestStepEngineBeforeEventFailsClosed(t *testing.T) {
	tests := []struct {
		name      string
		event     HookEvent
		edition   string
		onFailure string
		wantErr   bool
	}{
		{name: "before, unpinned, no on_failure fails the operation", event: BeforeTerraformApply, wantErr: true},
		{name: "before, pinned on the date fails", event: BeforeTerraformApply, edition: stepBeforeOnFailureDate, wantErr: true},
		{name: "before, pinned earlier warns", event: BeforeTerraformApply, edition: "2026-11-27"},
		{name: "after, unpinned warns", event: AfterTerraformApply},
		{name: "before, explicit warn warns", event: BeforeTerraformApply, onFailure: OnFailureWarn},
		{name: "before, explicit ignore ignores", event: BeforeTerraformApply, onFailure: OnFailureIgnore},
		{name: "before, explicit fail fails", event: BeforeTerraformApply, onFailure: OnFailureFail, wantErr: true},
		{name: "after, explicit fail fails", event: AfterTerraformApply, onFailure: OnFailureFail, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := stepExecContext(failingStepHook(tt.onFailure))
			ctx.Event = tt.event
			ctx.AtmosConfig = &schema.AtmosConfiguration{Edition: tt.edition}
			_, err := stepEngine{}.Run(ctx)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestStepsEngineBeforeEventFailsClosed(t *testing.T) {
	hook := func(onFailure string) *Hook {
		return &Hook{Kind: stepsKindName, OnFailure: onFailure, With: []any{map[string]any{"type": "log"}}}
	}
	run := func(event HookEvent, edition, onFailure string) error {
		ctx := stepsExecContext(hook(onFailure))
		ctx.Event = event
		ctx.AtmosConfig = &schema.AtmosConfiguration{Edition: edition}
		_, err := stepsEngine{}.Run(ctx)
		return err
	}
	require.Error(t, run(BeforeTerraformApply, "", ""))
	require.NoError(t, run(BeforeTerraformApply, "2026-11-27", ""))
	require.NoError(t, run(AfterTerraformApply, "", ""))
	require.NoError(t, run(BeforeTerraformApply, "", OnFailureWarn))
}

func TestApplyOnFailureInvalidPinPropagates(t *testing.T) {
	ctx := stepExecContext(failingStepHook(""))
	ctx.Event = BeforeTerraformApply
	ctx.AtmosConfig = &schema.AtmosConfiguration{Edition: "not-a-date"}
	_, err := stepEngine{}.Run(ctx)
	require.Error(t, err)
}

package yq

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	logging "gopkg.in/op/go-logging.v1"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestLoggerLevel tests LoggerLevel's level mapping for different
// configurations. It is a pure function -- it no longer sets the global
// level itself, so that setting the level and running the evaluation it
// governs can be scoped together under WithEvaluationLevel instead
// of racing a concurrent caller's own SetLevel.
func TestLoggerLevel(t *testing.T) {
	tests := []struct {
		name   string
		config *schema.AtmosConfiguration
		want   logging.Level
	}{
		{name: "nil config is silent", config: nil, want: SilentLevel},
		{name: "non-trace log level is silent", config: &schema.AtmosConfiguration{Logs: schema.Logs{Level: "Info"}}, want: SilentLevel},
		{name: "trace log level enables debug", config: &schema.AtmosConfiguration{Logs: schema.Logs{Level: logLevelTrace}}, want: logging.DEBUG},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, LoggerLevel(tt.config))
		})
	}
}

func TestEvaluateWrapsInvalidExpressionWithSentinel(t *testing.T) {
	_, err := Evaluate(nil, "a: 1\n", ".a |||", Decoding{Unmarshal: func(string) (any, error) { return nil, nil }})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrYqEvaluation)
	assert.Contains(t, err.Error(), "failed to evaluate YQ expression '.a |||'")
}

func TestEvaluateWrapsDecodeFailureWithSentinelAndCause(t *testing.T) {
	errDecode := errors.New("decode failed")
	_, err := Evaluate(nil, "a:\n  b: 1\n  c: 2\n", ".a", Decoding{Unmarshal: func(string) (any, error) { return nil, errDecode }})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrYqEvaluation)
	assert.ErrorIs(t, err, errDecode, "the underlying cause is kept")
}

func TestEvaluateReturnsSingleLineTextWhenDecodingFails(t *testing.T) {
	// A one-line result that cannot be decoded is returned as its text, not as an error.
	got, err := Evaluate(nil, "a: [1]\n", ".a", Decoding{Unmarshal: func(string) (any, error) { return nil, errors.New("decode failed") }})
	require.NoError(t, err)
	assert.Equal(t, "[1]", got)
}

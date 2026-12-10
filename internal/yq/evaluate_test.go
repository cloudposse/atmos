package yq

import (
	"testing"

	"github.com/stretchr/testify/assert"
	logging "gopkg.in/op/go-logging.v1"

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

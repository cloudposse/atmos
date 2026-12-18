package pro

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBlockEnabled(t *testing.T) {
	assert.True(t, BlockEnabled(map[string]any{}), "a present block is enabled by default")
	assert.True(t, BlockEnabled(map[string]any{"enabled": true}))
	assert.False(t, BlockEnabled(map[string]any{"enabled": false}))
	assert.True(t, BlockEnabled(map[string]any{"enabled": "false"}), "only a boolean false disables")
}

package flags

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestChoiceTitle(t *testing.T) {
	assert.Equal(t, "Environment to deploy to", ChoiceTitle("  Environment to deploy to ", "environment"))
	assert.Equal(t, "Choose environment", ChoiceTitle("", "environment"))
	assert.Equal(t, "Choose environment", ChoiceTitle("   ", "environment"))
}

func TestFlagSkipHint(t *testing.T) {
	assert.Equal(t, "Pass --stack (-s) or set ATMOS_STACK to skip this prompt · esc to cancel", FlagSkipHint("stack", "s", "ATMOS_STACK"))
	assert.Equal(t, "Pass --stack to skip this prompt · esc to cancel", FlagSkipHint("stack", "", ""))
}

func TestArgumentSkipHint(t *testing.T) {
	assert.Equal(t, "Pass it as the first argument to skip this prompt · esc to cancel", ArgumentSkipHint(0))
	assert.Equal(t, "Pass it as the fifth argument to skip this prompt · esc to cancel", ArgumentSkipHint(4))
	assert.Equal(t, "Pass it as argument 6 to skip this prompt · esc to cancel", ArgumentSkipHint(5))
}

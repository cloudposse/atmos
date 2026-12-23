package cache

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDefaultExcludedPaths_ContainsKnownSubdirs(t *testing.T) {
	assert.Equal(t, []string{"aws-sso", "azure-device-code", "aws-webflow", "auth", "terraform/registry/tls"}, DefaultExcludedPaths())
}

func TestDefaultExcludedPaths_ReturnsCopy(t *testing.T) {
	got := DefaultExcludedPaths()
	got[0] = "mutated"
	got[len(got)-1] = "mutated"

	again := DefaultExcludedPaths()
	assert.Equal(t, "aws-sso", again[0], "mutating the returned slice must not affect the source list")
	assert.Equal(t, "terraform/registry/tls", again[len(again)-1], "mutating the returned slice must not affect the source list")
}

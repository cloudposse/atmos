package cachepaths

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTLSSubdir(t *testing.T) {
	assert.Equal(t, "terraform/registry/tls", TLSSubdir)
}

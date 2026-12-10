package output

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
)

func TestRegistry(t *testing.T) {
	ctrl := gomock.NewController(t)
	first, second := NewMockReader(ctrl), NewMockReader(ctrl)

	r := NewRegistry()
	r.Register("container", first)
	r.Register("packer", second)

	got, err := r.ReaderFor("container")
	require.NoError(t, err)
	assert.Same(t, first, got)
	assert.Equal(t, []string{"container", "packer"}, r.Types())

	_, err = r.ReaderFor("ansible")
	require.ErrorIs(t, err, errUtils.ErrOutputReaderNotFound)
	assert.Contains(t, err.Error(), "container")

	// A later registration for the same type replaces the earlier one.
	r.Register("container", second)
	got, err = r.ReaderFor("container")
	require.NoError(t, err)
	assert.Same(t, second, got)
}

func TestDefaultRegistry_Register(t *testing.T) {
	ctrl := gomock.NewController(t)
	reader := NewMockReader(ctrl)

	Register("output-test-type", reader)
	t.Cleanup(func() {
		defaultRegistry.mu.Lock()
		delete(defaultRegistry.readers, "output-test-type")
		defaultRegistry.mu.Unlock()
	})

	got, err := Default().ReaderFor("output-test-type")
	require.NoError(t, err)
	assert.Same(t, reader, got)
}

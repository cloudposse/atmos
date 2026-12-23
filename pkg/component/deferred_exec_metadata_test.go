package component

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeferredExecMetadata_FlushSendsOnceAndAppliesFailure(t *testing.T) {
	d := &DeferredExecMetadata{}
	var postErrs []error
	d.Defer(func(postErr error) {
		postErrs = append(postErrs, postErr)
	})
	assert.Empty(t, postErrs, "deferring does not send")

	hookErr := errors.New("after hook failed")
	assert.True(t, d.Flush(hookErr))
	assert.False(t, d.Flush(hookErr), "a second flush has nothing to send")
	assert.Equal(t, []error{hookErr}, postErrs)
}

func TestDeferredExecMetadata_NilAndEmptyHoldersAreNoOps(t *testing.T) {
	var nilHolder *DeferredExecMetadata
	assert.False(t, nilHolder.Flush(nil))
	assert.False(t, (&DeferredExecMetadata{}).Flush(nil))
}

func TestWithDeferredExecMetadata_RoundTripsThroughOptions(t *testing.T) {
	d := &DeferredExecMetadata{}
	assert.Same(t, d, DeferredExecMetadataFromOptions(WithDeferredExecMetadata(d)))
	assert.Nil(t, DeferredExecMetadataFromOptions())
}

func TestWithExecMetadataFailureMarker_RoundTripsThroughOptions(t *testing.T) {
	called := false
	marker := ExecMetadataFailureMarkerFromOptions(WithExecMetadataFailureMarker(func(any) { called = true }))
	assert.NotNil(t, marker)
	marker(nil)
	assert.True(t, called)
	assert.Nil(t, ExecMetadataFailureMarkerFromOptions())
}

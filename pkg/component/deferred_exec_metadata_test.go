package component

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeferredExecMetadata_FlushSendsOnceAndAppliesFailure(t *testing.T) {
	d := &DeferredExecMetadata{}
	var postErrs []error
	d.Defer(func(postErr error, markFailed func(any)) {
		postErrs = append(postErrs, postErr)
		markFailed(nil)
	})
	assert.Empty(t, postErrs, "deferring does not send")

	marked := 0
	hookErr := errors.New("after hook failed")
	assert.True(t, d.Flush(hookErr, func(any) { marked++ }))
	assert.False(t, d.Flush(hookErr, func(any) { marked++ }), "a second flush has nothing to send")
	assert.Equal(t, []error{hookErr}, postErrs)
	assert.Equal(t, 1, marked)
}

func TestDeferredExecMetadata_NilAndEmptyHoldersAreNoOps(t *testing.T) {
	var nilHolder *DeferredExecMetadata
	assert.False(t, nilHolder.Flush(nil, nil))
	assert.False(t, (&DeferredExecMetadata{}).Flush(nil, nil))
}

func TestWithDeferredExecMetadata_RoundTripsThroughOptions(t *testing.T) {
	d := &DeferredExecMetadata{}
	assert.Same(t, d, DeferredExecMetadataFromOptions(WithDeferredExecMetadata(d)))
	assert.Nil(t, DeferredExecMetadataFromOptions())
}
